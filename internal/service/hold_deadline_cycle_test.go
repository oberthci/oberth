package service_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestHoldDeadlineAfterResumedCycleRealStore(t *testing.T) {
	f, db, r := deadlineCycleFixture(t)
	// Another step owns the frozen exclusion; only build's cycle can suppress
	// its later deadline diagnosis.
	var err error
	recordDeadlineCycle(t, f, r, "pickup")
	r, err = db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	recordDeadlineCycle(t, f, r, "resume")
	step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed, DisplayReason: "step timed out", FailureClass: stepmodel.FailureDeadline}
	if err = db.SaveProgress(t.Context(), runID, stateport.Progress{Steps: []stepmodel.RunStep{step}}); err != nil {
		t.Fatal(err)
	}
	r, err = db.Run(t.Context(), runID)
	if err != nil || len(r.Assistance.Cycles) != 2 || r.Assistance.Cycles[1].Outcome != "failed" || r.Origin.AssistanceExclusion.Step != "another" {
		t.Fatal("fixture did not isolate cycle evidence", r, err)
	}
	call, err := f.s.PrepareRunHoldList(t.Context(), workerCaller(), apicontract.RunHoldListArgs{ID: runID})
	if err != nil {
		t.Fatal(err)
	}
	page, err := call(t.Context())
	if err != nil || len(page.Holds) != 0 {
		t.Fatal("recorded cycle became a false deadline refusal", page, err)
	}
	assertResumedDeadlineStats(t, f, r)
}

func assertResumedDeadlineStats(t *testing.T, f *fixture, r stateport.Run) {
	t.Helper()
	stats, err := f.c.HoldStore.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(stats)
	if err != nil {
		t.Fatal(err)
	}
	var fresh model.AssistStats
	if err = json.Unmarshal(raw, &fresh); err != nil {
		t.Fatal(err)
	}
	c := fresh.Totals
	if c.HoldsOffered != 2 || c.HoldsNotOffered != 0 || len(c.NotOfferedReasons) != 0 || c.FailedStepsWithoutRecordedHold != 0 || c.Resumes != 1 {
		t.Fatal("cycle listing and stats disagree", string(raw))
	}
}

func recordDeadlineCycle(t *testing.T, f *fixture, r stateport.Run, operation string) {
	t.Helper()
	path := "build"
	if operation == "pickup" {
		path = "another"
	}
	q := stateport.HoldAction{RunID: r.ID, Step: path, NodeID: path, PodUID: path + "-pod", Revision: r.Revision, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: operation, NativeUID: r.Origin.NativeUID(), Generation: 1}}
	if err := f.c.HoldStore.Assist(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
		t.Fatal(err)
	}
	r, err := f.c.Runs.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q.Revision = r.Revision
	q.Cycle.Operation, q.Cycle.Outcome, q.Cycle.Exit = "finish", "failed", new(7)
	if err = f.c.HoldStore.Assist(t.Context(), stateport.Action{Actor: "native"}, q); err != nil {
		t.Fatal(err)
	}
}

func deadlineCycleFixture(t *testing.T) (*fixture, *store.Store, stateport.Run) {
	t.Helper()
	f := setup(t)
	db := landedStore(t, f)
	landedRepository(t, db)
	b := batch(t)
	b.Runs[0].Request.Assist = new(true)
	view := landedAdmission(t, runID, b.Runs[0].Request).View()
	sibling := view.Plan.Entries[0]
	sibling.Path, sibling.Name = "another", "another"
	view.Plan.Entries = append(view.Plan.Entries, sibling)
	prepared, err := admissioncontract.Seal(view)
	if err != nil {
		t.Fatal(err)
	}
	b.Runs[0].Prepared = prepared
	if _, err = db.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	useNoticeStore(t, f, db)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	bindDeadlineRun(t, db, r)
	r, err = db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	return f, db, r
}
