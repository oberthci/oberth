package service

import (
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type holdSnapshot struct {
	holds []model.LiveHold
	err   error
}

// present includes an unavailable observation so a hold needing inspection stays visible.
func (live holdSnapshot) present() bool { return len(live.holds) > 0 || live.err != nil }

func projectHoldSummary(view *stepmodel.RunSummary, steps []stepmodel.RunStep, live holdSnapshot) {
	if terminal(view.Status) {
		return
	}
	unknown, verified, blocked := summarizeHoldSnapshot(view.ID, steps, live)
	if unknown {
		projectUnknownHoldSummary(view, steps, live)
	}
	for i := range view.Steps {
		for _, h := range live.holds {
			if h.Actionable && holdSummaryBinding(view.ID, steps, h) && h.RerunFrom[view.Steps[i].Path] {
				view.Steps[i].RerunFrom = true
			}
		}
	}
	projectHeldSteps(view, steps, live.holds)
	if live.started(view, steps) {
		view.Status = stepmodel.RunRunning
	}
	if verified {
		view.DisplayReason = stepmodel.ReasonHeld
		view.Detail = "An admitted Pod is held for a fix."
	} else if blocked != nil {
		reason, detail := holdPresentation(*blocked)
		view.DisplayReason, view.Detail = reason, detail
	}
}

// A failed lookup alone is not evidence that execution started.
func (live holdSnapshot) started(view *stepmodel.RunSummary, steps []stepmodel.RunStep) bool {
	for _, hold := range live.holds {
		if hold.RunID == view.ID && (hold.AvailabilityUnknown || holdSummaryBinding(view.ID, steps, hold)) {
			return true
		}
	}
	return live.err != nil && (view.Running+view.Passed+view.Failed+view.Unknown > 0 || slices.ContainsFunc(steps, stepmodel.RunStep.Started))
}

func holdPresentation(hold model.LiveHold) (string, string) {
	reason := hold.Reason
	detail := strings.TrimSpace(hold.Detail + " " + hold.Remedy)
	if reason == "starting" {
		detail = strings.TrimSpace(reason + " " + detail)
		reason = stepmodel.ReasonHeld
	}
	return reason, detail
}

func summarizeHoldSnapshot(run string, steps []stepmodel.RunStep, live holdSnapshot) (bool, bool, *model.LiveHold) {
	unknown, verified := live.err != nil, false
	var blocked *model.LiveHold
	for _, h := range live.holds {
		if h.RunID == run {
			unknown = unknown || h.AvailabilityUnknown
			bound := holdSummaryBinding(run, steps, h)
			verified = verified || bound && h.Actionable
			if bound && !h.Actionable && blocked == nil {
				copy := h
				blocked = &copy
			}
		}
	}
	return unknown, verified, blocked
}

func projectUnknownHoldSummary(view *stepmodel.RunSummary, steps []stepmodel.RunStep, live holdSnapshot) {
	view.DisplayReason = "hold state unknown"
	view.Detail = "Live holds for a fix could not be verified. List holds or retry."
	for i := range view.Steps {
		unknown := live.err != nil
		for _, h := range live.holds {
			if h.AvailabilityUnknown && holdMatchesStep(view.ID, steps[i], h) {
				unknown = true
			}
		}
		if unknown && view.Steps[i].Status == stepmodel.StepRunning {
			view.Steps[i].HoldAvailabilityUnknown = true
			view.Steps[i].Status = stepmodel.StepUnknown
			view.Steps[i].DisplayReason = "hold state unknown"
			if n := len(view.Steps[i].Attempts); n > 0 {
				view.Steps[i].Attempts[n-1].Status = stepmodel.StepUnknown
			}
		}
	}
}

func holdMatchesStep(run string, step stepmodel.RunStep, h model.LiveHold) bool {
	if h.RunID != run || h.Step != step.Path || len(step.Attempts) == 0 {
		return false
	}
	a := step.Attempts[len(step.Attempts)-1]
	return h.NodeID != "" && h.PodName != "" && h.NodeID == a.NodeID && h.PodName == a.PodName
}

// A hold is live observation, independent of whether an assist cycle has begun.
func projectHeldSteps(view *stepmodel.RunSummary, steps []stepmodel.RunStep, holds []model.LiveHold) {
	for i, step := range steps {
		for _, hold := range holds {
			if !heldCurrentAttempt(view.ID, step, hold) {
				continue
			}
			if hold.Reason == model.HoldClosedReason || hold.Reason == model.HoldReleasedReason {
				view.Steps[i].DisplayReason = hold.Reason
				view.Steps[i].Detail = hold.Remedy
				continue
			}
			view.Steps[i].HoldReason = hold.HoldReason
			view.Steps[i].Status = stepmodel.StepHeld
			view.Steps[i].DisplayReason = stepmodel.ReasonHeld
			if hold.Reason != "" {
				reason, detail := holdPresentation(hold)
				view.Steps[i].DisplayReason, view.Steps[i].Detail = reason, detail
			}
			view.Steps[i].Attempts[len(step.Attempts)-1].Status = stepmodel.StepHeld
		}
	}
}

func heldCurrentAttempt(run string, step stepmodel.RunStep, hold model.LiveHold) bool {
	return (step.Status == stepmodel.StepRunning || step.Status == stepmodel.StepQueued) && heldStepBinding(run, hold) && holdMatchesStep(run, step, hold)
}

func heldStepBinding(run string, hold model.LiveHold) bool {
	return hold.State == "held" && hold.BoundTo(run)
}

func holdSummaryBinding(run string, steps []stepmodel.RunStep, hold model.LiveHold) bool {
	for _, step := range steps {
		if step.Path == hold.Step {
			return heldCurrentAttempt(run, step, hold)
		}
	}
	return heldStepBinding(run, hold)
}

// Keep planner choices on their exact live target. The sealed plan bounds
// the paths and the planner refuses a second running Pod. Run detail keeps
// its paged per-step flags instead of repeating all paths on every page.
func listUpstreamSteps(run string, rows []model.LiveHold) {
	for i := range rows {
		h := &rows[i]
		if !h.Actionable || !heldStepBinding(run, *h) {
			continue
		}
		for path, allowed := range h.RerunFrom {
			if allowed && path != "" {
				h.FromSteps = append(h.FromSteps, path)
			}
		}
		slices.Sort(h.FromSteps)
	}
}
