package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A tail is a finite snapshot. Live previews never enter retained cursor space.
func (s *flowSession) tailStepLog(request apicontract.RunLogsArgs, step stepmodel.RunStep) (stepmodel.RunSummary, error) {
	var logs apicontract.LogResult
	if err := s.invokeLog("run_logs", request, &logs); err != nil {
		return stepmodel.RunSummary{}, err
	}
	var cursor logCursor
	run, err := s.logStatus(logs, request.ID, &cursor)
	if err != nil {
		return run, err
	}
	return run, s.finishLogStep(logs, &cursor, run, step.Path)
}

func tailSnapshot(request apicontract.RunLogsArgs) bool { return request.Tail != nil && *request.Tail }

func logSelectionFinished(run stepmodel.RunSummary, request apicontract.RunLogsArgs) bool {
	return logRunFinished(run) || request.Step != "" || tailSnapshot(request)
}
