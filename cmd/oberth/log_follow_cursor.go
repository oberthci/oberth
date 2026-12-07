package main

import (
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func advanceFollowCursor(request *apicontract.RunLogsArgs, logs apicontract.LogResult, cursor *logCursor, held bool) error {
	if tailSnapshot(*request) && cursor.offset == nil {
		cursor.tailEnd = logs.Meta.EndByteOffset
	}
	if err := advanceLogCursor(logs, cursor); err != nil {
		return err
	}
	if held && tailSnapshot(*request) && !logs.Meta.HasMore {
		request.Tail = new(false)
		cursor.offset = new(cursor.tailEnd)
	}
	return nil
}

func logStepHeld(run stepmodel.RunSummary, path string) bool {
	return slices.ContainsFunc(run.Steps, func(step stepmodel.RunStep) bool {
		return step.Path == path && step.Status == stepmodel.StepHeld
	})
}
