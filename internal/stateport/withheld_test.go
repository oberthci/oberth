package stateport

import (
	"testing"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestWithheldReasonSurvivesEveryNativeStatus(t *testing.T) {
	for _, status := range []stepmodel.StepStatus{stepmodel.StepPending, stepmodel.StepQueued, stepmodel.StepRunning, stepmodel.StepPassed, stepmodel.StepFailed, stepmodel.StepSkipped, stepmodel.StepUnknown} {
		plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", CredentialIntent: true, CredentialReason: admissioncontract.CredentialWithheldReason}}}
		steps := PlanSteps(plan, []stepmodel.RunStep{{Path: "build", Status: status, DisplayReason: "build command failed", Detail: "native detail"}})
		if len(steps) != 1 || steps[0].Status != status || steps[0].DisplayReason != admissioncontract.CredentialWithheldReason || steps[0].Detail != "native detail" {
			t.Fatal("projection lost withholding or changed status", steps)
		}
	}
}
