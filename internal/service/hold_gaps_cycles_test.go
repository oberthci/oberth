package service_test

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"reflect"
	"testing"
	"time"
)

func TestHoldGapsCycleKeepsOpenerAndResumer(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Kind: "cycle", Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
	for _, op := range []string{"claim", "exec", "exec", "resume"} {
		r, err = db.Run(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		q.Revision = r.Revision
		q.Cycle.Operation = op
		who := "opener"
		q.Argv, q.TimeoutS = nil, 0
		if op == "exec" {
			who = "repairer"
			q.Argv, q.TimeoutS = []string{"true"}, 60
		}
		if op == "resume" {
			who = "resumer"
		}
		if err = db.Assist(t.Context(), stateport.Action{Actor: who}, q); err != nil {
			t.Fatal(err)
		}
	}
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(got.AssistCycles) != 1 {
		t.Fatal(got, err)
	}
	cycle := got.AssistCycles[0]
	equalHoldGaps(t, []any{cycle.Actor, cycle.ResumedBy, cycle.ResumedAt != nil, cycle.ExecCount, got.HoldCounts != nil}, []any{"opener", "resumer", true, 2, true})
	equalHoldGaps(t, got.HoldCounts.Resumed, 1)
}

func TestHoldGapsEndMergesBridgeAndCLI(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	c := holdWorker()
	if err := f.s.RecordHoldDelivery(t.Context(), c, []model.HeldNotice{h.HeldNotice}, f.c.Now()); err != nil {
		t.Fatal(err)
	}
	c.LeaseSession = ""
	if _, err := claimHold(t, f, c, nil); err != nil {
		t.Fatal(err)
	}
	h.State = "expired"
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	page, err := db.Events(t.Context(), stateport.EventFilter{RunIDs: []string{runID}, Kinds: []model.EventKind{model.EventRunHoldEnded}, InitialHistory: true, Limit: 20})
	if err != nil || len(page.Events) != 1 {
		t.Fatal(page, err)
	}
	var end model.HoldEnd
	if err = json.Unmarshal(page.Events[0].Data, &end); err != nil {
		t.Fatal(err)
	}
	equalHoldGaps(t, len(end.Participants), 1)
	equalHoldGaps(t, []bool{end.Participants[0].ToldAt != nil, end.Participants[0].Working}, []bool{true, true})
	stats, err := db.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: f.c.Now().Add(-time.Hour), Until: f.c.Now().Add(time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	equalHoldGaps(t, stats.ParticipantsSince, new(end.At))
	equalHoldGaps(t, stats.ParticipantsPartial, true)
}

func TestHoldGapsRootStepNamesAreReadable(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunFailed)
	r.Admission.Plan.Entries = []admissioncontract.PlanEntry{{Path: "", Name: "verify"}}
	r.Steps = []stepmodel.RunStep{{Path: "", Name: "verify", Status: stepmodel.StepFailed}}
	r.Failure = &stepmodel.FailureRecord{Class: stepmodel.FailureAuthor}
	r.Origin.AssistRequested, r.Origin.HoldExcluded = true, true
	r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHeld}
	f.store.native.SeedRun(r)
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: r.ID})
	got, err := execute(t.Context(), call, err)
	if err != nil || got.Failure == nil || got.Failure.Step != "verify" || got.AssistanceExclusion.Step != "verify" {
		t.Fatal(got, err)
	}
}

func equalHoldGaps(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v; want %#v", got, want)
	}
}

func TestHoldGapsBusyRunRemainsReadable(t *testing.T) {
	f, db, h := observationHoldFixture(t)
	r, err := db.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	q := stateport.HoldAction{RunID: r.ID, Kind: "cycle", Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Argv: []string{"true"}, TimeoutS: 60, Cycle: &stateport.AssistCycleChange{NativeUID: r.Origin.NativeUID(), Generation: h.Generation, Operation: "exec"}}
	for range stateport.AssistStatsRowCap + 1 {
		r, err = db.Run(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		q.Revision = r.Revision
		if err = db.Assist(t.Context(), stateport.Action{Actor: "repairer"}, q); err != nil {
			t.Fatal(err)
		}
	}
	call, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	got, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal("optional counters prevented run inspection", err)
	}
	equalHoldGaps(t, got.HoldCounts, (*model.HoldCounts)(nil))
	equalHoldGaps(t, len(got.AssistCycles), 1)
	equalHoldGaps(t, got.AssistCycles[0].ExecCount, stateport.AssistStatsRowCap+1)
}
