package service_test

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldStatsAuthorizesRunScopeAndRechecks(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.CreatedAt = at().Add(-time.Hour)
	r.Steps = []stepmodel.RunStep{{Path: "missed", Status: stepmodel.StepFailed}}
	r.Admission.Plan.Entries = append(r.Admission.Plan.Entries, admissioncontract.PlanEntry{Path: "missed", HoldArmed: true})
	r.Assistance.Cycles = []model.AssistCycle{{RunID: r.ID, Step: "build", Sequence: 1, Outcome: "expired"}}
	f.store.native.SeedRun(r)
	hidden := r.Clone()
	hidden.ID = "11111111111111111111111111111111"
	hidden.Repo = "hidden/team/widget"
	f.store.native.SeedRun(hidden)
	call, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{View: "full"})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil || got.Totals.HoldsOffered != 1 || len(got.Repositories) != 1 || got.Repositories[0].Repo != repository {
		t.Fatal(got, err)
	}
	assertHoldStatsActivity(t, got, r.ID)
	assertHoldStatsReason(t, got)
	if _, err = f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{Repo: hidden.Repo}); err == nil {
		t.Fatal("hidden repo accepted")
	}
	if _, err = f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{Since: "1h"}); err == nil {
		t.Fatal("invalid window accepted")
	}
	delete(f.store.Actors, caller().Fingerprint)
	if _, err = call(t.Context()); err == nil {
		t.Fatal("revoked actor received aggregate")
	}
	if f.store.Calls()["Assist"] != 0 || f.store.Calls()["RefuseHold"] != 0 {
		t.Fatal("read performed a write", f.store.Calls())
	}
}

func TestPreReserveResumeRefusalsKeepActualReasonWithoutRevision(t *testing.T) {
	f := heldFixture(t)
	h := fixtureHold(runID)
	before, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	call, err := f.s.PrepareRunResume(t.Context(), workerCaller(), apicontract.RunResumeArgs{ID: runID, Step: h.Step, PodUID: h.PodUID, HoldGeneration: h.Generation + 1})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = call(t.Context()); err == nil {
		t.Fatal("stale generation resumed")
	}
	after, err := f.store.Run(t.Context(), runID)
	if err != nil || after.Revision != before.Revision || after.Assistance.Count != 0 {
		t.Fatal("refusal changed run", after, err)
	}
	if f.store.Calls()["RefuseHold"] != 1 {
		t.Fatal("refusal audit missing", f.store.Calls())
	}
	var record stateport.HoldAudit
	rows := f.store.native.Audits()
	if err := json.Unmarshal([]byte(rows[len(rows)-1].Details), &record); err != nil || record.RefusalReason != "hold generation changed" {
		t.Fatal(rows, err)
	}
}

func assertHoldRefusalAudit(t *testing.T, rows []model.AuditAction, reason string) {
	t.Helper()
	if len(rows) != 1 {
		t.Fatal("expected exactly one refusal audit", rows)
	}
	var record stateport.HoldAudit
	if err := json.Unmarshal([]byte(rows[0].Details), &record); err != nil {
		t.Fatal(err)
	}
	if rows[0].Action != "run.assist" || record.Kind != "refusal" || record.RefusalReason != reason {
		t.Fatal("refusal was not audit-only", record)
	}
}

func assertHoldRefusalWhen(t *testing.T, rows []model.AuditAction, reason string, recorded bool) {
	t.Helper()
	if recorded {
		assertHoldRefusalAudit(t, rows, reason)
		return
	}
	if len(rows) != 0 {
		t.Fatal("unexpected refusal audit", rows)
	}
}

func assertHoldStatsReason(t *testing.T, got apicontract.RunHoldStats) {
	t.Helper()
	if got.Totals.FailedStepsWithoutRecordedHold != 1 || len(got.Totals.UnrecordedHoldReasons) != 1 || got.Totals.UnrecordedHoldReasons[0] != (model.AssistReasonCount{Reason: "armed hold not recorded", Count: 1}) {
		t.Fatal("service lost unrecorded hold explanation", got)
	}
}

func TestHoldStatsFakeWholeCohort(t *testing.T) {
	f := heldFixture(t)
	r, err := f.store.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	r.CreatedAt = at().Add(-time.Hour)
	r.Assistance.Cycles = []model.AssistCycle{{RunID: r.ID, Step: "build", Sequence: 1, Outcome: "expired"}}
	for i := range 1100 {
		r.ID = fmt.Sprintf("%032x", i+1)
		f.store.native.SeedRun(r)
	}
	call, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call(t.Context())
	if err != nil || got.Partial || got.Totals.HoldsOffered != 1100 {
		t.Fatal("fake retained request-wide page cap", got, err)
	}
}

func assertHoldStatsActivity(t *testing.T, got apicontract.RunHoldStats, id string) {
	t.Helper()
	if got.Totals.RunCount != 1 || got.Totals.MedianHoldsOfferedPerRun == nil || *got.Totals.MedianHoldsOfferedPerRun != 1 || len(got.Totals.TopHoldRuns) != 1 || got.Totals.TopHoldRuns[0].ID != id || got.Totals.TopHoldRuns[0].Repo != repository || got.Totals.SkewNote == "" {
		t.Fatal("summary leaked hidden runs or lost authorized activity", got)
	}
}

func TestHoldStatsSevenDayByteBudget(t *testing.T) {
	f := sevenDayStatsFixture(t)
	got := holdStats(t, f, apicontract.RunHoldStatsArgs{Since: "7d"})
	full := holdStats(t, f, apicontract.RunHoldStatsArgs{Since: "7d", View: "full"})
	fullRaw, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	if len(fullRaw) <= 12000 || len(full.Repositories) != 9 || full.Totals.WindowRunCount != 9 {
		t.Fatalf("fixture must exercise the budget with all nine repositories, got %d bytes and %d repository rows", len(fullRaw), len(full.Repositories))
	}
	if len(full.Definitions) == 0 || full.Totals.Agents == nil {
		t.Fatal("full statistics lost the metric definitions or the per-agent rows")
	}
	full.Repositories, full.RepairedRuns, full.Definitions, full.Totals.Agents = nil, nil, nil, nil
	if !reflect.DeepEqual(got, full) {
		t.Error("summary changed data outside the optional rows")
	}
	assertHoldStatsBudget(t, got, len(fullRaw))
}

func assertHoldStatsBudget(t *testing.T, got apicontract.RunHoldStats, fullBytes int) {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("seven-day statistics: summary %d bytes, full %d bytes", len(raw), fullBytes)
	if len(raw) >= 12000 {
		t.Errorf("seven-day statistics must be below 12,000 bytes")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"repositories", "repaired_runs", "definitions"} {
		if _, ok := fields[field]; ok {
			t.Errorf("unexpected default statistics field %q", field)
		}
	}
	var totals map[string]json.RawMessage
	if err := json.Unmarshal(fields["totals"], &totals); err != nil || totals["agents"] != nil {
		t.Errorf("default statistics carry per-agent rows: %v", err)
	}
}

func sevenDayStatsFixture(t *testing.T) *fixture {
	t.Helper()
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	for i := range 9 {
		name := fmt.Sprintf("widget-%d", i)
		r.Repo, r.ID = "origin/team/"+name, fmt.Sprintf("%032x", i+1)
		r.CreatedAt = at().AddDate(0, 0, -(1 + i%6))
		r.Assistance.Cycles = []model.AssistCycle{{RunID: r.ID, Step: "build", Sequence: 1, Outcome: "expired"}}
		f.store.native.SeedRepository(stateport.Repository{ID: int64(i + 2), Upstream: "origin", Name: name, Canonical: r.Repo})
		f.store.native.SeedRun(r)
	}
	return f
}
