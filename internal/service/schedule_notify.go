package service

import (
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Progress and terminal delivery can succeed independently. Read the
// final attempt from this verdict, never from an older progress write.
func scheduleOutcome(r *stateport.Run, o *FinishedRun) {
	notify := r.ScheduleNotify()
	if o.Status != stepmodel.RunPassed || notify.Step == "" {
		return
	}
	path := r.Admission.Plan.StepPath(notify.Step)
	for _, step := range o.Steps {
		if step.Path != path || step.Status != stepmodel.StepPassed {
			continue
		}
		switch step.ScheduleOutcome {
		case "ran":
			return
		case "skipped":
			r.ScheduleSkipped = true
			return
		}
	}
	o.Status, o.Reason = stepmodel.RunFailed, "Schedule outcome missing or invalid"
}
