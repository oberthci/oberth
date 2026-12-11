package service_test

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestFromStepQueuedAssistStaysPickedUp(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPending, stepmodel.StepQueued} {
		t.Run(string(status), func(t *testing.T) {
			f := heldFixture(t)
			h := fixtureHold(runID)
			f.holds.ResumeFunc = func(ctx context.Context, _ stateport.Run, _ model.LiveHold, q service.HoldResumption) error {
				_, err := acceptHeldDispatch(ctx, q)
				return err
			}
			if _, err := resumeLive(t, f, h); err != nil {
				t.Fatal(err)
			}
			f.holds.setLive(runID, nil)
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "build", Status: status, Attempts: []stepmodel.StepAttempt{{NodeID: "node", Attempt: 1, Status: stepmodel.StepFailed}, {NodeID: "node", Attempt: 2, Status: status}}}})
			assistState(t, f, "picked-up")
		})
	}
}
