package service_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldStatsRejectsRunUntil(t *testing.T) {
	f := holdStatsScopeFixture(t)
	end := at().Add(-2 * time.Hour)
	q := apicontract.RunHoldStatsArgs{Run: runID, Until: end.Format(time.RFC3339)}
	if _, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), q); err == nil {
		t.Fatal("accepted run together with until")
	}
}

func TestHoldStatsSelectedRangeKeepsHistory(t *testing.T) {
	f := holdStatsScopeFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Ref = "refs/heads/fix/example"
	r.Status = stepmodel.RunFailed
	r.FinishedAt = new(at().Add(-40 * time.Minute))
	f.store.native.SeedRun(r)
	next := r.Clone()
	next.ID = otherStatsRun
	next.Status = stepmodel.RunPassed
	next.CreatedAt = at().Add(-20 * time.Minute)
	next.StartedAt = new(next.CreatedAt)
	next.FinishedAt = new(at().Add(-5 * time.Minute))
	next.Assistance.Cycles = nil
	next.Origin = model.RunOrigin{}
	f.store.native.SeedRun(next)
	since := at().Add(-2 * time.Hour).Format(time.RFC3339)
	until := at().Format(time.RFC3339)
	for _, q := range []apicontract.RunHoldStatsArgs{{ID: runID, Since: since, Until: until}, {ID: runID, Since: since + "/" + until}, {Since: since + "/" + until}} {
		got := holdStats(t, f, q)
		t.Logf("id=%s since=%s until=%s holds=%d closed=%d open=%d", q.ID, q.Since, q.Until, got.Totals.HoldsOffered, got.RedToGreen.All.Episodes, got.RedToGreen.Open)
		if got.Totals.HoldsOffered != 1 || got.RedToGreen.All.Episodes != 1 || got.RedToGreen.Open != 0 {
			t.Error("lost the clean pass in the selected window")
		}
	}
	one := holdStats(t, f, apicontract.RunHoldStatsArgs{Run: runID})
	if one.Totals.WindowRunCount != 1 || one.RedToGreen.All.Episodes != 0 || one.RedToGreen.Open != 1 {
		t.Fatal("run must keep its one-run history", one.RedToGreen, one.Totals.WindowRunCount)
	}
}

func TestHoldStatsAllWindowsUseRunStart(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.CreatedAt = at().AddDate(0, 0, -31)
	r.StartedAt = new(at().Add(-time.Hour))
	r.Assistance.Cycles = []model.AssistCycle{{RunID: r.ID, Step: "build", Sequence: 1, Outcome: "expired"}}
	f.store.native.SeedRun(r)
	from, to := at().Add(-2*time.Hour).Format(time.RFC3339), at().Format(time.RFC3339)
	for _, q := range []apicontract.RunHoldStatsArgs{
		{}, {Since: "24h"}, {Since: "7d"}, {Since: "30d"}, {Since: from},
		{Since: from, Until: to}, {Since: from + "/" + to}, {ID: r.ID, Since: from + "/" + to}, {ID: r.ID, Since: from, Until: to}, {ID: r.ID}, {Run: r.ID},
	} {
		for _, view := range []string{"", "full"} {
			q.View = view
			assertStartWindow(t, q, holdStats(t, f, q), *r.StartedAt)
		}
	}
}

func assertStartWindow(t *testing.T, q apicontract.RunHoldStatsArgs, got apicontract.RunHoldStats, start time.Time) {
	t.Helper()
	if got.Totals.HoldsOffered != 1 || got.Totals.WindowRunCount != 1 || got.CoveredThrough == nil || !got.CoveredThrough.Equal(start) {
		t.Errorf("window %+v: offered=%d runs=%d coverage=%v", q, got.Totals.HoldsOffered, got.Totals.WindowRunCount, got.CoveredThrough)
	}
	if q.View == "full" && (len(got.Definitions) == 0 || got.Definitions[0].Meaning != "Runs started in [since, until), using creation time for runs that never started.") {
		t.Error("incorrect server window definition", got.Definitions)
	}
}

func TestHoldStatsNeverStartedUsesCreation(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.Assistance.Cycles = []model.AssistCycle{{RunID: r.ID, Step: "build", Sequence: 1, Outcome: "expired"}}
	from, to := at().Add(-2*time.Hour).Format(time.RFC3339), at().Format(time.RFC3339)
	// Never-started runs still enter at creation, including the exclusive end bound.
	r.StartedAt, r.CreatedAt = nil, at().Add(-time.Hour)
	f.store.native.SeedRun(r)
	if got := holdStats(t, f, apicontract.RunHoldStatsArgs{Since: from, Until: to}); got.Totals.WindowRunCount != 1 || got.CoveredThrough == nil || !got.CoveredThrough.Equal(r.CreatedAt) {
		t.Fatal("missing creation fallback", got)
	}
	r.CreatedAt = at()
	f.store.native.SeedRun(r)
	if got := holdStats(t, f, apicontract.RunHoldStatsArgs{Since: from, Until: to}); got.Totals.WindowRunCount != 0 {
		t.Fatal("included exclusive end", got.Totals)
	}
}
