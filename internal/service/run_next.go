package service

import (
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const nextFullRun = "git push oberth HEAD -o oberth.run=1"

// runNext uses scoped view facts without probing or mutating execution.
// Admission and Argo still validate every explicitly requested retry.
func runNext(r stateport.Run, v stepmodel.RunSummary, live holdSnapshot, permissions nextPermissions) string {
	var command string
	switch {
	case permissions.savedPatch && permissions.pushOnly && permissions.push:
		command = nextFullRun + " # review patch and commit first"
	case permissions.savedPatch:
		command = "oberth run patch " + publicerr.ShellWord(r.ID)
		if permissions.push {
			command = boundedNext(command+" #commit; push -o oberth.run=1", command)
		}
	case !terminal(r.Status):
		command = nextLive(r, live, permissions.holdWait)
	case r.Status == stepmodel.RunFailed:
		command = nextFailure(r, v, permissions)
	case r.Status == stepmodel.RunPassed:
		command = nextPassed(r, v, permissions)
	default:
		command = nextReadCommand(r)
	}
	return boundedNext(command, boundedNext(nextReadCommand(r), "oberth run list"))
}

func nextLive(r stateport.Run, live holdSnapshot, holdWait bool) string {
	log := "oberth log " + publicerr.ShellWord(r.ID)
	for _, h := range live.holds {
		if live.err != nil || !h.Actionable || h.AvailabilityUnknown || !holdSummaryBinding(r.ID, r.Steps, h) {
			continue
		}
		step := r.StepNames().StepSelector(h.Step)
		if strings.ContainsAny(step, "\r\n\x00") || strings.HasPrefix(step, "-") {
			return log
		}
		command := log + " " + publicerr.ShellWord(step)
		if h.RemainingMS > 0 && !h.TTLPaused {
			timed := fmt.Sprintf("%s # %dm left to pick up", command, (h.RemainingMS+59999)/60000)
			if utf8.RuneCountInString(timed) <= 80 {
				return timed
			}
		}
		return boundedNext(command, log)
	}
	command := "oberth run wait " + publicerr.ShellWord(r.ID)
	if holdWait {
		command += " --until held"
	}
	return command
}

func nextFailure(r stateport.Run, v stepmodel.RunSummary, p nextPermissions) string {
	if p.newer != "" {
		return "oberth run get " + publicerr.ShellWord(p.newer) + " # newer run"
	}
	if r.DisplayReason == "pipeline changed; push for a full run" && p.push {
		return nextFullRun
	}
	if r.Failure == nil {
		return nextReadCommand(r)
	}
	switch r.Failure.Class {
	case stepmodel.FailureInfrastructure:
		if p.rerun {
			return nextAction(p, "rerun", "oberth run rerun "+publicerr.ShellWord(r.ID))
		}
	case stepmodel.FailureAuthor:
		return nextAuthorFailure(r, v, p)
	}
	return nextReadCommand(r)
}

func nextAuthorFailure(r stateport.Run, v stepmodel.RunSummary, p nextPermissions) string {
	if !nextResume(r) || !p.resume {
		if p.push && p.patch {
			return nextFullRun + " # fix and commit first"
		}
		return nextReadCommand(r)
	}
	command := "git push oberth HEAD # run_resume " + publicerr.ShellWord(r.ID)
	if p.pushOnly {
		return "git push oberth HEAD -o oberth.resume=1"
	}
	if v.Exact && v.Total > 0 && v.Passed < v.Total {
		return boundedNext(command+fmt.Sprintf("; ~%d/%d steps", v.Total-v.Passed, v.Total), command)
	}
	return command
}

func nextResume(r stateport.Run) bool {
	return resumableBranch(r) && nextBranch(r) && r.HasAdmission && r.Origin.NativeUID() != ""
}

func nextPassed(r stateport.Run, v stepmodel.RunSummary, p nextPermissions) string {
	if r.Origin.Resumed() {
		if p.rerun {
			return nextAction(p, "rerun", "oberth run rerun "+publicerr.ShellWord(r.ID))
		}
		return nextReadCommand(r)
	}
	if r.Origin.HoldExcluded {
		return nextReadCommand(r)
	}
	if p.promote && v.DisplayReason == "" {
		return nextAction(p, "promote", "oberth promote "+publicerr.ShellWord(*r.CommitSHA))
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

func boundedNext(command, fallback string) string {
	if utf8.RuneCountInString(command) <= 80 {
		return command
	}
	return fallback
}

// A run that never reached a workflow has refusal details, not workflow logs.
func nextReadCommand(r stateport.Run) string {
	if !r.HasAdmission && r.Origin.NativeUID() == "" {
		return "oberth run get " + publicerr.ShellWord(r.ID) + " --detail"
	}
	return "oberth log " + publicerr.ShellWord(r.ID)
}

func nextAction(p nextPermissions, action, command string) string {
	if p.pushOnly {
		return "Ask an operator to " + action + "."
	}
	return command
}
