package service

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A hold is live observation, independent of whether an assist cycle has begun.
func projectHeldSteps(view *stepmodel.RunSummary, steps []stepmodel.RunStep, holds []model.LiveHold) {
	for i, step := range steps {
		if step.Status != stepmodel.StepRunning || len(step.Attempts) == 0 {
			continue
		}
		attempt := step.Attempts[len(step.Attempts)-1]
		for _, hold := range holds {
			if !heldStepBinding(view.ID, hold) || hold.Step != step.Path || hold.NodeID != attempt.NodeID || hold.PodName != attempt.PodName {
				continue
			}
			view.Steps[i].Status = stepmodel.StepHeld
			view.Steps[i].DisplayReason = "held for debugging"
			view.Steps[i].Attempts[len(step.Attempts)-1].Status = stepmodel.StepHeld
		}
	}
}

func heldStepBinding(run string, hold model.LiveHold) bool {
	return hold.RunID == run && hold.State == "held" && !hold.AvailabilityUnknown && hold.Generation > 0 && hold.PodUID != "" && hold.NodeID != "" && hold.PodName != ""
}
