package service_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

const (
	otherStatsRun  = "fedcba01000000000000000000000002"
	hiddenStatsRun = "11111111111111111111111111111111"
	hiddenRepo     = "hidden/team/widget"
)

// run_hold_stats reads one run (its answer equals that run's hold record) or
// an RFC3339 range of run starts, besides the rolling windows (#2581).
func TestHoldStatsReadsOneRunOrTimeRange(t *testing.T) {
	f := holdStatsScopeFixture(t)
	window := holdStats(t, f, apicontract.RunHoldStatsArgs{})
	if window.Totals.RunCount != 3 {
		t.Fatal("rolling window lost a run", window.Totals)
	}
	offered := 0
	for _, id := range []string{runID, otherStatsRun[:8]} {
		offered += checkRunHoldStats(t, f, id)
	}
	if offered == 0 || offered != window.Totals.HoldsOffered {
		t.Fatal("per-run answers do not add up to the window", offered, window.Totals.HoldsOffered)
	}
	checkRangeHoldStats(t, f)
	for _, q := range []apicontract.RunHoldStatsArgs{
		{Since: at().Format(time.RFC3339) + "/" + at().Add(-time.Hour).Format(time.RFC3339)},
		{Since: "yesterday"}, {ID: runID, Since: "yesterday"}, {Since: at().Format(time.RFC3339) + "/later"},
		{Run: runID, ID: runID},
		{Run: hiddenStatsRun}, {Run: runID, Repo: hiddenRepo}, {Run: "abc"},
	} {
		if _, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), q); err == nil {
			t.Fatal("accepted", q)
		}
	}
}

func TestHoldStatsRunIgnoresUnreadableSince(t *testing.T) {
	f := holdStatsScopeFixture(t)
	for _, id := range []string{runID, otherStatsRun[:8]} {
		want := holdStats(t, f, apicontract.RunHoldStatsArgs{Run: id})
		for _, since := range []string{"yesterday", "bad/range", "30d"} {
			got := holdStats(t, f, apicontract.RunHoldStatsArgs{Run: id, Since: since})
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("run %s: since %q changed its statistics: %+v", id, since, got)
			}
		}
	}
}

// checkRangeHoldStats reads closed ranges, which select runs by start, and an
// open range, which ends now.
func checkRangeHoldStats(t *testing.T, f *fixture) {
	t.Helper()
	for since, want := range map[string]string{
		at().Add(-2*time.Hour).Format(time.RFC3339) + "/" + at().Format(time.RFC3339):                   runID,
		at().Add(-4*time.Hour).Format(time.RFC3339) + "/" + at().Add(-2*time.Hour).Format(time.RFC3339): otherStatsRun,
	} {
		got := holdStats(t, f, apicontract.RunHoldStatsArgs{Since: since})
		// Live claims come from current leases, so a past range end leaves them unknown.
		if len(got.Totals.TopHoldRuns) != 1 || got.Totals.TopHoldRuns[0].ID != want || !got.Since.Before(got.Until) || (got.Claims == nil) != got.Until.Before(at()) {
			t.Fatal("range selected the wrong runs", since, got.Totals)
		}
	}
	if got := holdStats(t, f, apicontract.RunHoldStatsArgs{Since: at().Add(-4 * time.Hour).Format(time.RFC3339Nano)}); got.Totals.RunCount != 3 || !got.Until.Equal(at()) {
		t.Fatal("open range does not end now", got.Until, got.Totals)
	}
}

// holdStatsScopeFixture seeds three visible runs, one started at the same
// instant as the fixture run so only the run filter keeps it out, and a run
// in a repository the caller cannot see.
func holdStatsScopeFixture(t *testing.T) *fixture {
	t.Helper()
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.CreatedAt, r.StartedAt = at().Add(-time.Hour), new(at().Add(-time.Hour))
	r.Assistance.Cycles = []model.AssistCycle{{RunID: r.ID, Step: "build", Sequence: 1, Outcome: "expired"}}
	f.store.native.SeedRun(r)
	other := r.Clone()
	other.ID, other.CreatedAt, other.StartedAt = otherStatsRun, at().Add(-3*time.Hour), new(at().Add(-3*time.Hour))
	other.Assistance.Cycles = []model.AssistCycle{{RunID: other.ID, Step: "build", Sequence: 1, Outcome: "expired"}, {RunID: other.ID, Step: "test", Sequence: 2, Outcome: "released"}}
	f.store.native.SeedRun(other)
	twin := r.Clone()
	twin.ID, twin.Assistance.Cycles = "0123456789abcdef0123456789abcdef", nil
	f.store.native.SeedRun(twin)
	hidden := r.Clone()
	hidden.ID, hidden.Repo = hiddenStatsRun, hiddenRepo
	f.store.native.SeedRun(hidden)
	return f
}

// checkRunHoldStats reads one run and returns its offered holds after
// comparing the answer with that run's hold record.
func checkRunHoldStats(t *testing.T, f *fixture, id string) int {
	t.Helper()
	got := holdStats(t, f, apicontract.RunHoldStatsArgs{Run: id, Since: "30d"})
	c := got.Totals
	if len(c.TopHoldRuns) != 1 {
		t.Fatal("run read lost its run", id, c)
	}
	record, err := f.store.HoldCounts(t.Context(), c.TopHoldRuns[0].ID)
	if err != nil || record == nil {
		t.Fatal(record, err)
	}
	answer := model.HoldCounts{Offered: c.HoldsOffered, Opened: c.HoldsOpened, ExecPatchOrResume: c.HoldsWithExecPatchOrResume, PatchOrResume: c.HoldsWithPatchOrResume, Resumed: c.HoldsResumed, Failed: c.HoldsFailed, Passed: c.HoldsPassed}
	counts := *record
	counts.StepEnds = nil
	if c.RunCount != 1 || c.TopHoldRuns[0].ID[:8] != id[:8] || !reflect.DeepEqual(answer, counts) || !got.Until.Equal(at()) || got.Claims == nil {
		t.Fatalf("run %s: stats %+v over %d runs, hold record %+v", id, answer, c.RunCount, *record)
	}
	return c.HoldsOffered
}

func holdStats(t *testing.T, f *fixture, q apicontract.RunHoldStatsArgs) apicontract.RunHoldStats {
	t.Helper()
	call, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), q)
	if err != nil {
		t.Fatal(q, err)
	}
	got, err := call(t.Context())
	if err != nil || got.Partial {
		t.Fatal(q, got, err)
	}
	return got
}

// A rolling window keeps current leases even if reading the cohort takes time.
func TestHoldStatsClaimsAtReadTime(t *testing.T) {
	f := holdStatsScopeFixture(t)
	f.c.Now = func() time.Time { return at().Add(time.Duration(f.offset.Add(1))) }
	f.restart(t)
	from := at().Add(-4 * time.Hour).Format(time.RFC3339)
	for _, q := range []apicontract.RunHoldStatsArgs{
		{}, {Since: "24h"}, {Since: "7d"}, {Since: "30d"}, {Since: from}, {Run: runID},
	} {
		if got := holdStats(t, f, q); got.Claims == nil {
			t.Errorf("current read %+v lost live claims", q)
		}
	}
	for _, end := range []time.Time{at().Add(-time.Hour), at().Add(time.Hour)} {
		q := apicontract.RunHoldStatsArgs{Since: from + "/" + end.Format(time.RFC3339)}
		if got := holdStats(t, f, q); got.Claims != nil {
			t.Errorf("range %s reported live claims at a different instant", q.Since)
		}
	}
}

// A native step may start ahead of the service clock. The exclusive end must
// include the run without presenting a future lease expiry as a current fact.
func TestHoldStatsRunAheadOfReadTime(t *testing.T) {
	f := holdStatsScopeFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.StartedAt = new(at().Add(2 * time.Second))
	f.store.native.SeedRun(r)
	f.store.native.SeedIssue(model.Issue{
		ID: 1, Repo: repository, Upstream: "origin", State: model.IssueOpen,
		Lock: &model.IssueLock{Owner: "operator", Agent: "worker", AcquiredAt: at().Add(-time.Hour + time.Second), ExpiresAt: at().Add(time.Second)},
	})
	current := holdStats(t, f, apicontract.RunHoldStatsArgs{Repo: repository})
	if current.Claims == nil || current.Claims.LiveBySource["explicit"] != 1 {
		t.Fatal("missing live claim", current.Claims)
	}
	got := holdStats(t, f, apicontract.RunHoldStatsArgs{Run: runID})
	if got.Totals.RunCount != 1 || got.Totals.HoldsOffered != 1 || got.Claims != nil {
		t.Fatalf("run count %d offers %d future claims %+v", got.Totals.RunCount, got.Totals.HoldsOffered, got.Claims)
	}
}
