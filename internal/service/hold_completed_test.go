package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCompletedStepDoesNotPromiseInitialHoldResume(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPassed, stepmodel.StepFailed, stepmodel.StepSkipped} {
		t.Run(string(status), func(t *testing.T) {
			f := heldFixture(t)
			r, err := f.store.Run(t.Context(), runID)
			if err != nil {
				t.Fatal(err)
			}
			r.Assistance = model.AssistHistory{}
			f.store.native.SeedRun(r)
			f.store.native.SeedSteps(runID, []stepmodel.RunStep{{Path: "build", Status: status}, {Path: "test", Status: stepmodel.StepRunning}})
			f.holds.setLive(runID, nil)
			before := f.store.Calls()["Assist"]
			_, err = resumeLive(t, f, fixtureHold(runID))
			checkGoneHoldRefusal(t, err, "no active hold", model.HoldGoneRemedy)
			if f.store.Calls()["Assist"] != before {
				t.Fatal("completed step accepted a resume")
			}
		})
	}
}
