package main

import (
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func defaultLogContainer(steps []stepmodel.RunStep, selector logcontract.Selector, entries []runlog.ContainerLog) (logcontract.Selector, []apicontract.Container) {
	if selector.Container != "" {
		return selector, nil
	}
	for _, step := range steps {
		matches := selector.StepSet && selector.Step == step.Path
		if selector.NodeID != "" {
			matches = slices.ContainsFunc(step.Attempts, func(a stepmodel.StepAttempt) bool { return a.NodeID == selector.NodeID })
		}
		if !matches {
			continue
		}
		if entry := runningLogContainer(step, selector.NodeID, entries); entry != nil {
			selector.NodeID, selector.Container = entry.NodeID, entry.Container
			return selector, []apicontract.Container{{NodeID: entry.NodeID, PodName: entry.PodName, Container: entry.Container}}
		}
		if failed := failedLogContainer(step, selector.NodeID, entries); failed != nil {
			selector.NodeID, selector.Container = failed.NodeID, failed.Container
			return selector, []apicontract.Container{{NodeID: failed.NodeID, PodName: failed.PodName, Container: failed.Container}}
		}
	}
	return selector, nil
}

func runningLogContainer(step stepmodel.RunStep, node string, entries []runlog.ContainerLog) *runlog.ContainerLog {
	if step.Status != stepmodel.StepRunning && step.Status != stepmodel.StepHeld {
		return nil
	}
	for i := len(entries) - 1; i >= 0; i-- {
		entry := &entries[i]
		if entry.Step == step.Path && entry.Main && entry.State == runlog.Following && (node == "" || node == entry.NodeID) {
			return entry
		}
	}
	return nil
}

func failedLogContainer(step stepmodel.RunStep, node string, entries []runlog.ContainerLog) *stepmodel.LogSelector {
	if step.Status != stepmodel.StepFailed {
		return nil
	}
	for i := len(step.Attempts) - 1; i >= 0; i-- {
		attempt := step.Attempts[i]
		if attempt.Status != stepmodel.StepFailed || node != "" && node != attempt.NodeID {
			continue
		}
		if i == len(step.Attempts)-1 && authoredLogFailure(step, attempt.NodeID, entries) {
			return nil
		}
		for j := len(step.Logs) - 1; j >= 0; j-- {
			hint := step.Logs[j]
			if hint.NodeID != attempt.NodeID || hint.Container == "" {
				continue
			}
			if authoredLogContainer(hint, entries) {
				return nil
			}
			return &hint
		}
		return nil
	}
	return nil
}

// Authored exit evidence takes precedence over retained startup hints.
func authoredLogFailure(step stepmodel.RunStep, node string, entries []runlog.ContainerLog) bool {
	return step.HasAuthoredExit() &&
		slices.ContainsFunc(entries, func(entry runlog.ContainerLog) bool { return entry.NodeID == node && entry.Main })
}

func authoredLogContainer(hint stepmodel.LogSelector, entries []runlog.ContainerLog) bool {
	return slices.ContainsFunc(entries, func(entry runlog.ContainerLog) bool {
		return entry.NodeID == hint.NodeID && entry.Container == hint.Container && entry.Main
	})
}

func endedLogMeta(run stateport.Run, steps []stepmodel.RunStep, selector logcontract.Selector, meta logcontract.Meta) logcontract.Meta {
	if run.Status != stepmodel.RunFailed || meta.Copying {
		return meta
	}
	for _, step := range steps {
		matches := selector.StepSet && selector.Step == step.Path
		if selector.NodeID != "" {
			matches = slices.ContainsFunc(step.Attempts, func(a stepmodel.StepAttempt) bool { return a.NodeID == selector.NodeID })
		}
		if matches && step.Status == stepmodel.StepFailed {
			meta = service.NativeLogMeta(step, meta)
		}
	}
	return meta
}

func defaultLogUnavailable(err error, run stateport.Run, containers []apicontract.Container) bool {
	code := publicerr.Classify(err).Code()
	return code == publicerr.InvalidTransition || code == publicerr.NotFound && run.Status == stepmodel.RunFailed && len(containers) > 0
}
