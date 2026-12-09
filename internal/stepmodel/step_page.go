package stepmodel

import "slices"

// PageSteps selects a bounded logical-step page without changing whole-run counts.
// The steps view chooses the same Failed, Running, All default as the run screen.
func (r *RunSummary) PageSteps(view string, offset, limit int) {
	view = r.stepView(view)
	if view == "failed" || view == "running" {
		r.Steps = slices.DeleteFunc(slices.Clone(r.Steps), func(step RunStep) bool {
			return string(step.Status) != view && (view != "running" || step.Status != StepHeld)
		})
	}
	start := min(offset, len(r.Steps))
	end := start + min(limit, len(r.Steps)-start)
	r.NextStepOffset = nil
	if end < len(r.Steps) {
		r.NextStepOffset = &end
	}
	r.Steps = r.Steps[start:end]
}

func (r RunSummary) stepView(view string) string {
	if view != "steps" {
		return view
	}
	if r.Failed > 0 {
		return "failed"
	}
	if r.Running > 0 {
		return "running"
	}
	return "all"
}
