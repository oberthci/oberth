package service

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Native failures and cancellations always win. On success, use the saved
// final attempt even if the workflow has already disappeared.
func (s *Service) scheduleOutcome(ctx context.Context, r *stateport.Run, o *FinishedRun) error {
	notify := r.ScheduleNotify()
	if o.Status != stepmodel.RunPassed || notify.Step == "" {
		return nil
	}
	steps, err := s.c.Runs.Steps(ctx, r.ID)
	if err != nil {
		return err
	}
	path := r.Admission.Plan.StepPath(notify.Step)
	for _, step := range steps {
		if step.Path != path || step.Status != stepmodel.StepPassed {
			continue
		}
		switch step.ScheduleOutcome {
		case "ran":
			return nil
		case "skipped":
			r.ScheduleSkipped = true
			return nil
		}
	}
	o.Status, o.Reason = stepmodel.RunFailed, "Schedule outcome missing or invalid"
	return nil
}
