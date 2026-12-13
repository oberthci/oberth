package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
)

func plainTail(f runlog.Filter) bool {
	return f.Tail && f.Pattern == "" && f.Offset == 0 && f.ByteOffset == nil
}

// failedStepTail covers stored failures. A held step stays running in the
// store; readArmedLog recognizes it by its live hold.
func failedStepTail(steps []stepmodel.RunStep, request runlog.ReadRequest) bool {
	if !plainTail(request.Filter) {
		return false
	}
	for _, step := range steps {
		matches := request.Selector.StepSet && step.Path == request.Selector.Step
		if request.Selector.NodeID != "" {
			matches = slices.ContainsFunc(step.Attempts, func(a stepmodel.StepAttempt) bool { return a.NodeID == request.Selector.NodeID })
		}
		if matches && step.Status == stepmodel.StepFailed {
			return true
		}
	}
	return false
}

func failureSearchHint(id string, q apicontract.RunLogsArgs, request runlog.ReadRequest, steps []stepmodel.RunStep) string {
	step := request.Selector.Step
	if step == "" {
		step = q.Step
	}
	if step == "" && len(steps) == 1 {
		step = steps[0].Name
	}
	target := commandWord(id)
	if step != "" {
		target += " " + commandWord(step)
	}
	return "Failure search: oberth log " + target + " --pattern 'FAIL|FAILED|panic:|Error:|error:'"
}

func failureSearchNeeded(request runlog.ReadRequest, body []byte, meta runlog.Meta, err error) bool {
	if err != nil || !request.EarlierFailures || request.Filter.Pattern != "" || !meta.Truncated || meta.Detail != "" || meta.Reason != "" && !meta.LivePreview {
		return false
	}
	return !runlog.HasFailureMarker(body)
}
