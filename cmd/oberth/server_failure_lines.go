package main

import (
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
)

func failedStepTail(steps []stepmodel.RunStep, request runlog.ReadRequest) bool {
	f := request.Filter
	if !f.Tail || f.Pattern != "" || f.Offset != 0 || f.ByteOffset != nil {
		return false
	}
	for _, step := range steps {
		matches := request.Selector.StepSet && step.Path == request.Selector.Step
		if request.Selector.NodeID != "" {
			matches = slices.ContainsFunc(step.Attempts, func(a stepmodel.StepAttempt) bool { return a.NodeID == request.Selector.NodeID })
		}
		if matches && (step.Status == stepmodel.StepFailed || step.Status == stepmodel.StepHeld) {
			return true
		}
	}
	return false
}
