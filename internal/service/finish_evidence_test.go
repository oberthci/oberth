package service_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestArmedFailureFinishesWithoutPublication(t *testing.T) {
	t.Parallel()
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "failed", true: "missing"}[missing], func(t *testing.T) {
			f := setup(t)
			r := f.seed(stepmodel.RunRunning)
			r.Admission.Plan.Entries[0].HoldArmed = true
			f.store.native.SeedRun(r)
			if !missing {
				f.store.native.SeedNodes(r.ID, []stateport.Node{{NodeID: "native", Path: "build", Attempt: 1, Status: stepmodel.StepFailed, Exit: new(7)}})
			}
			if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: r.ID, Status: stepmodel.RunPassed, NativePhase: new(stepmodel.NativeSucceeded)}); err != nil {
				t.Fatal(err)
			}
			stored, err := f.store.Run(t.Context(), r.ID)
			if err != nil || stored.Status != stepmodel.RunPassed || !stored.Origin.HasAssistance() || stored.Origin.Assisted || len(f.store.native.PublicationValues()) != 0 {
				t.Fatal("held failure changed native result or supplied evidence", stored, err)
			}
			_, err = f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
			requireCode(t, err, publicerr.Forbidden)
			page, err := f.s.EventsSince(t.Context(), caller(), eventsInput{})
			if err != nil || len(page.Events) != 1 || page.Events[0].Kind != "run.finished" {
				t.Fatal("finish event missing", page, err)
			}
		})
	}
}

func TestHeldAbandonedOrExpiredToleratedFailureNeverEvidence(t *testing.T) {
	for _, outcome := range []string{"abandoned", "expired"} {
		t.Run(outcome, func(t *testing.T) { checkHeldToleratedFailure(t, outcome) })
	}
}

func checkHeldToleratedFailure(t *testing.T, outcome string) {
	t.Helper()
	f, state, path, h := realNoticeFixture(t)
	if err := f.s.Held(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	// An out-of-band rerun leaves a physically continuous passing native attempt.
	node := stateport.Node{NodeID: h.NodeID, Path: h.Step, Attempt: 1, Status: stepmodel.StepPassed, Exit: new(0), PodUID: h.PodUID, PodContinuity: true}
	landedRawNodes(t, path, runID, []stateport.Node{node})
	r, err := state.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	if outcome == "abandoned" {
		r = contracttest.BindCycleRun(t, state, r)
		if err = state.Assist(t.Context(), stateport.Action{Actor: "operator"}, stateport.HoldAction{RunID: r.ID, Revision: r.Revision, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: "abandon", NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}); err != nil {
			t.Fatal(err)
		}
	} else {
		f.offset.Store(int64(2 * time.Hour))
	}
	if err = f.s.Finished(t.Context(), service.FinishedRun{RunID: r.ID, Status: stepmodel.RunPassed, NativePhase: new(stepmodel.NativeSucceeded)}); err != nil {
		t.Fatal(err)
	}
	r, err = state.Run(t.Context(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != stepmodel.RunPassed || !r.Origin.HasAssistance() || r.Assistance.Count != 0 {
		t.Fatal("tolerated hold supplied evidence", r)
	}
	_, err = f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	requireCode(t, err, publicerr.Forbidden)
	pubs, err := state.Publications(t.Context(), stateport.RecordFilter{Repositories: []string{repository}, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if len(pubs) != 0 {
		t.Fatal("held run published", pubs)
	}
}

func TestUnobservedHeldRetryCannotProjectOrPromote(t *testing.T) {
	f := setup(t)
	r := f.seed(stepmodel.RunRunning)
	r.Origin.AssistRequested = true
	r.Admission.Plan.Entries[0].HoldArmed = true
	f.store.native.SeedRun(r)
	// No held event or intervention was observed. Both native pods have continuity.
	f.store.native.SeedNodes(r.ID, []stateport.Node{
		{NodeID: "failed", Path: "build", Attempt: 1, Status: stepmodel.StepFailed, Exit: new(7), PodUID: "first", PodContinuity: true},
		{NodeID: "passed", Path: "build", Attempt: 2, Status: stepmodel.StepPassed, Exit: new(0), PodUID: "second", PodContinuity: true},
	})
	if err := f.s.Finished(t.Context(), service.FinishedRun{RunID: r.ID, Status: stepmodel.RunPassed, NativePhase: new(stepmodel.NativeSucceeded)}); err != nil {
		t.Fatal(err)
	}
	stored, err := f.store.Run(t.Context(), r.ID)
	if err != nil || stored.Status != stepmodel.RunPassed || !stored.Origin.HoldExcluded || stored.Origin.Assisted || len(f.store.native.PublicationValues()) != 0 {
		t.Fatal("unobserved earlier hold became CI evidence", stored, err)
	}
	_, err = f.s.PreparePromote(t.Context(), workerCaller(), apicontract.PromoteArgs{Repo: repository, SHA: head})
	requireCode(t, err, publicerr.Forbidden)
}
