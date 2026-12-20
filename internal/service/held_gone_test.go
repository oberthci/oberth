package service_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHeldHeaderTracksAbsenceUnknownAndSecondHold(t *testing.T) {
	for _, next := range []string{"build", "test"} {
		t.Run(next, func(t *testing.T) { checkHeldHeaderLifecycle(t, next) })
	}
}

func checkHeldHeaderLifecycle(t *testing.T, next string) {
	t.Helper()
	f := heldFixture(t)
	claimCurrentHold(t, f)
	frozen := model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: "build"}
	read := func(want model.AssistanceExclusion) {
		t.Helper()
		got, err := f.s.RunGet(t.Context(), caller(), viewQuery{ID: runID})
		if err != nil {
			t.Fatal(err)
		}
		checkServerAssistanceHeader(t, got, want)
		stored, err := f.store.Run(t.Context(), runID)
		if err != nil || got.AssistanceExclusion != frozen || stored.Origin.AssistanceExclusion != frozen || !stored.Origin.HasAssistance() {
			t.Fatal("header read changed exclusion", got.AssistanceExclusion, stored.Origin, err)
		}
	}
	read(frozen)
	f.holds.setLive(runID, nil)
	read(model.AssistanceExclusion{})
	f.holds.Listing = func(context.Context, stateport.Run) ([]model.LiveHold, error) {
		return nil, fmt.Errorf("hold observer unavailable")
	}
	read(frozen)
	f.holds.Listing = nil
	h := fixtureHold(runID)
	h.AvailabilityUnknown = true
	f.holds.setLive(runID, []model.LiveHold{h})
	read(frozen)
	h.AvailabilityUnknown = false
	h.Generation++
	if next == "test" {
		h.Step, h.NodeID, h.PodName, h.PodUID = next, "test-node", "test-pod", "test-uid"
		steps, err := f.store.native.Steps(t.Context(), runID)
		if err != nil {
			t.Fatal(err)
		}
		steps[1].Status = stepmodel.StepRunning
		steps[1].Diagnostic = &stepmodel.NativeDiagnostic{Source: "node", WorkflowUID: "workflow-uid"}
		steps[1].Attempts = []stepmodel.StepAttempt{{NodeID: h.NodeID, PodName: h.PodName, Status: stepmodel.StepRunning}}
		f.store.native.SeedSteps(runID, steps)
	}
	f.holds.setLive(runID, []model.LiveHold{h})
	read(model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: next})
}
