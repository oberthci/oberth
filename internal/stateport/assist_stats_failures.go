package stateport

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (a *assistAccumulator) failures(ctx context.Context, f AssistStatsRun, holds []model.AssistCycle) error {
	r := f.Run
	failed, err := statsFailedSteps(ctx, f, holds)
	if err != nil {
		return err
	}
	if len(failed) > 0 {
		a.counts.AssistedFailedRuns++
	}
	a.counts.FailedSteps += len(failed)
	recorded, err := statsRecordedPaths(ctx, r, holds, failed)
	if err != nil {
		return err
	}
	armed, err := a.planFailures(ctx, r, failed, recorded)
	if err != nil {
		return err
	}
	reasons, err := a.nativeFailures(ctx, r, failed, recorded)
	if err != nil {
		return err
	}
	a.counts.FailedStepsWithoutRecordedHold += len(failed)
	for path := range failed {
		if err := ctx.Err(); err != nil {
			return err
		}
		a.unrecorded[unrecordedHoldReason(r, path, reasons[path], armed[path])]++
	}
	return nil
}

// Index per-run evidence once. Duplicate paths retain the first nonempty
// native reason, and any armed entry, as the original ordered scans did.
func (a *assistAccumulator) planFailures(ctx context.Context, r Run, failed, recorded map[string]bool) (map[string]bool, error) {
	armed := map[string]bool{}
	for _, e := range r.Admission.Plan.Entries {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		armed[e.Path] = armed[e.Path] || e.HoldArmed
		if reason := e.UnarmedReason(); reason != "" {
			if failed[e.Path] && !recorded[e.Path] {
				a.counts.HoldsNotOffered++
				a.notOffered[reason]++
				delete(failed, e.Path)
			}
		}
	}
	return armed, nil
}

func statsRecordedPaths(ctx context.Context, r Run, holds []model.AssistCycle, failed map[string]bool) (map[string]bool, error) {
	recorded := map[string]bool{}
	for _, path := range r.Assistance.Steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		recorded[path] = true
	}
	for _, c := range holds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		recorded[c.Step] = true
		delete(failed, c.Step)
	}
	return recorded, nil
}

func (a *assistAccumulator) nativeFailures(ctx context.Context, r Run, failed, recorded map[string]bool) (map[string]string, error) {
	reasons := map[string]string{}
	for _, s := range r.Steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if reasons[s.Path] == "" {
			reasons[s.Path] = unrecordedStepHoldReason(s)
		}
		if !failed[s.Path] || recorded[s.Path] {
			continue
		}
		if reason := nativeHoldNotOfferedReason(r, s); reason != "" {
			a.counts.HoldsNotOffered++
			a.notOffered[reason]++
			delete(failed, s.Path)
		}
	}
	return reasons, nil
}

func statsFailedSteps(ctx context.Context, f AssistStatsRun, holds []model.AssistCycle) (map[string]bool, error) {
	r := f.Run
	failed := map[string]bool{}
	for _, n := range f.Nodes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if n.Status == stepmodel.StepFailed || n.Status == stepmodel.StepHeld {
			failed[n.Path] = true
		}
	}
	for _, c := range holds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		failed[c.Step] = true
	}
	if r.Failure != nil {
		failed[r.Failure.Step] = true
	}
	// The current logical result supersedes failed attempts and hold history.
	for _, s := range r.Steps {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		switch s.Status {
		case stepmodel.StepFailed, stepmodel.StepHeld:
			failed[s.Path] = true
		case stepmodel.StepPassed:
			delete(failed, s.Path)
		}
	}
	return failed, nil
}
