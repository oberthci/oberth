package stateport

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// UnconfirmedHold distinguishes an initial observation gap from an ended cycle.
// Admission permits waiting for a hold; it never proves one exists.
func UnconfirmedHold(r Run, step string, steps []stepmodel.RunStep) *publicerr.Error {
	if step == "" || !r.Origin.AssistRequested || r.Status != stepmodel.RunRunning || completedHoldStep(steps, step) {
		return nil
	}
	// Cycle rows are paged; the per-step summary covers the whole run.
	if _, observed := r.Assistance.StepOutcomes[step]; observed {
		return nil
	}
	for _, entry := range r.Admission.Plan.Entries {
		if entry.Path == step && entry.HoldArmed {
			p := publicerr.New(publicerr.InvalidTransition, "Hold is not confirmed yet.", "Wait for the hold: oberth run wait <run> --until held; then retry.", nil)
			p.Detail = "After a step fails, its hold may still be preparing."
			return p
		}
	}
	return nil
}

func completedHoldStep(steps []stepmodel.RunStep, path string) bool {
	for _, step := range steps {
		if step.Path != path {
			continue
		}
		return step.Status == stepmodel.StepPassed || step.Status == stepmodel.StepFailed || step.Status == stepmodel.StepSkipped
	}
	return false
}
