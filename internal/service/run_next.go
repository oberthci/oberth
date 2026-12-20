package service

import (
	"fmt"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// runNext uses scoped view facts without probing or mutating execution.
// Admission and Argo still validate every explicitly requested retry.
func runNext(r stateport.Run, v stepmodel.RunSummary, live holdSnapshot, p nextPermissions) *stepmodel.NextStep {
	switch {
	case p.savedPatch && p.pushOnly && p.push:
		next := stepmodel.NextCall("run_patch", map[string]any{"id": r.ID})
		next.Before = "review_commit_push"
		next.Message = "Review the saved patch and commit it, then push for a full run."
		return next
	case p.savedPatch:
		next := stepmodel.NextCall("run_patch", map[string]any{"id": r.ID})
		if p.push {
			next.Message = "Commit the patch, then push for a full run."
		}
		return next
	case !terminal(r.Status):
		return nextLive(r, live)
	case r.Status == stepmodel.RunFailed:
		return nextFailure(r, v, p)
	case r.Status == stepmodel.RunPassed:
		return nextPassed(r, v, p)
	default:
		return nextReadCommand(r)
	}
}

func nextLive(r stateport.Run, live holdSnapshot) *stepmodel.NextStep {
	for _, h := range live.holds {
		if live.err != nil || !h.Actionable || h.AvailabilityUnknown || !holdSummaryBinding(r.ID, r.Steps, h) {
			continue
		}
		step := r.StepNames().StepSelector(h.Step)
		next := stepmodel.NextCall("run_logs", map[string]any{"id": r.ID, "step": step})
		if h.RemainingMS > 0 && !h.TTLPaused {
			next.Message = fmt.Sprintf("%dm left", (h.RemainingMS+59999)/60000)
			if h.OpenedMS > h.RemainingMS {
				next.Message += " to pick up"
			}
		}
		return next
	}
	next := stepmodel.NextCall("run_wait", map[string]any{"id": r.ID})
	return next
}

func nextFailure(r stateport.Run, v stepmodel.RunSummary, p nextPermissions) *stepmodel.NextStep {
	if p.newer != "" {
		next := stepmodel.NextCall("run_get", map[string]any{"id": p.newer})
		next.Message = "newer run"
		return next
	}
	if r.DisplayReason == "pipeline changed; push for a full run" && p.push {
		next := nextReadCommand(r)
		next.Before = "push_full_run"
		next.Message = "Push for a full run."
		return next
	}
	if p.failurePush {
		next := nextReadCommand(r)
		next.Before = "push_full_run"
		if p.resumePush {
			next.Before = "push_resume"
		}
		return next
	}
	if r.Failure == nil {
		return nextReadCommand(r)
	}
	switch r.Failure.Class {
	case stepmodel.FailureInfrastructure:
		if p.rerun {
			return nextAction(r, p, stepmodel.NextCall("run_rerun", map[string]any{"id": r.ID}), "rerun")
		}
	case stepmodel.FailureAuthor:
		return nextAuthorFailure(r, v, p)
	}
	return nextReadCommand(r)
}

func nextAuthorFailure(r stateport.Run, v stepmodel.RunSummary, p nextPermissions) *stepmodel.NextStep {
	// The timed choice above handled observed step failures. An admitted run
	// without that evidence still has a scoped read. A refusal can name a fix.
	if p.failureTiming && (r.HasAdmission || r.Origin.NativeUID() != "") {
		return nextReadCommand(r)
	}
	if !nextResume(r) || !p.resume {
		next := nextReadCommand(r)
		if p.push && p.patch {
			next.Before = "fix_commit_push"
			next.Message = "Fix and commit first, then push for a full run."
		}
		return next
	}
	next := nextReadCommand(r)
	next.Before = "push_fix"
	next.Message = "Fix and commit; push the fix, then call run_resume with its commit."
	if p.pushOnly {
		next.Before = "push_resume"
		next.Message = "Fix and commit, then push with oberth.resume=1."
	} else if v.Exact && v.Total > 0 && v.Passed < v.Total {
		next.Message += fmt.Sprintf(" ~%d/%d steps", v.Total-v.Passed, v.Total)
	}
	return next
}

func nextResume(r stateport.Run) bool {
	return resumableBranch(r) && nextBranch(r) && r.HasAdmission && r.Origin.NativeUID() != ""
}

func nextPassed(r stateport.Run, v stepmodel.RunSummary, p nextPermissions) *stepmodel.NextStep {
	if r.Origin.Resumed() {
		if p.rerun {
			return nextAction(r, p, stepmodel.NextCall("run_rerun", map[string]any{"id": r.ID}), "rerun")
		}
		return nextReadCommand(r)
	}
	if r.Origin.HoldExcluded {
		return nextReadCommand(r)
	}
	if p.promote && v.DisplayReason == "" {
		return nextAction(r, p, stepmodel.NextCall("promote", map[string]any{"repo": r.Repo, "sha": *r.CommitSHA}), "promote")
	}
	return nextReadCommand(r)
}

func nextPromotion(r stateport.Run) bool {
	return nextBranch(r) && r.Origin.Trigger == model.TriggerBranch && r.Origin.ScheduleEntry == "" && !r.Release && r.CommitSHA != nil
}

// A frozen default-branch snapshot distinguishes branch work without a forge read.
func nextBranch(r stateport.Run) bool {
	branch := r.DefaultBranch()
	return strings.HasPrefix(r.Ref, "refs/heads/") && branch != "" && r.Ref != branch
}

// A run that never reached a workflow has refusal details, not workflow logs.
func nextReadCommand(r stateport.Run) *stepmodel.NextStep {
	if !r.HasAdmission && r.Origin.NativeUID() == "" {
		return stepmodel.NextCall("run_get", map[string]any{"id": r.ID, "view": "full"})
	}
	return stepmodel.NextCall("run_logs", map[string]any{"id": r.ID})
}

func nextAction(r stateport.Run, p nextPermissions, call *stepmodel.NextStep, action string) *stepmodel.NextStep {
	if p.pushOnly {
		next := nextReadCommand(r)
		next.Before = "ask_operator"
		next.Message = "Ask an operator to " + action + "."
		return next
	}
	return call
}
