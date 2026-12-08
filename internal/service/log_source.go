package service

import (
	"context"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Source pages use the same verified hold projection as run_get, before reading
// the body so a stopped source can flush its final unterminated record.
func (s *Service) prepareSourceRead(ctx context.Context, run stateport.Run, q *apicontract.RunLogsArgs) (string, error) {
	q.SourceStopped = terminal(run.Status)
	if q.SourceStopped || q.NodeID == "" {
		return "", nil
	}
	steps, err := s.c.Runs.Steps(ctx, run.ID)
	if err != nil {
		return "", err
	}
	holds, err := s.liveHolds(ctx, run)
	if err != nil {
		return "", err
	}
	view := (stepmodel.RunSummary{ID: run.ID, Steps: steps}).Clone()
	projectHeldSteps(&view, steps, holds)
	for _, step := range view.Steps {
		stopped, reason := SourceStepStop(step, q.NodeID)
		if stopped {
			q.SourceStopped = true
			return reason, nil
		}
	}
	return "", nil
}

// SourceStepStop identifies completion of the exact selected native attempt.
func SourceStepStop(step stepmodel.RunStep, node string) (bool, string) {
	for _, attempt := range step.Attempts {
		if attempt.NodeID != node {
			continue
		}
		if step.Attempts[len(step.Attempts)-1].NodeID != node {
			return true, ""
		}
		if step.Status == stepmodel.StepHeld {
			return true, step.DisplayReason
		}
		if step.Status == stepmodel.StepPassed || step.Status == stepmodel.StepFailed || step.Status == stepmodel.StepSkipped {
			return true, ""
		}
	}
	return false, ""
}
