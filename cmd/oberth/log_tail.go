package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
)

// Held tails are finite snapshots. Live previews never enter retained cursor space.
func (s *flowSession) tailStepLog(request apicontract.RunLogsArgs, step stepmodel.RunStep) (stepmodel.RunSummary, error) {
	var cursor logCursor
	for {
		logs, err := s.currentLogPage(&request, &cursor)
		if err != nil {
			return stepmodel.RunSummary{}, err
		}
		if logs == nil {
			continue
		}
		run, err := s.logStatus(*logs, request.ID, &cursor)
		if err != nil {
			return run, err
		}
		if logs.Meta.LivePreview || !logs.Meta.HasMore {
			if err := s.finishLogStep(*logs, &cursor, run, step.Path); err != nil {
				return run, err
			}
			if step.Status == stepmodel.StepRunning && (logs.Content != "" || logReason(*logs) != "step is running") {
				return run, s.fact("step is running")
			}
			return run, nil
		}
		if err := advanceLogCursor(*logs, &cursor); err != nil {
			return run, err
		}
	}
}

func logReason(logs apicontract.LogResult) string {
	if logs.DisplayReason != "" {
		return logs.DisplayReason
	}
	return logs.Meta.Reason
}

func tailSnapshot(request apicontract.RunLogsArgs) bool { return request.Tail != nil && *request.Tail }

func logSelectionFinished(run stepmodel.RunSummary, request apicontract.RunLogsArgs) bool {
	return logRunFinished(run) || request.Step != "" || heldTailSnapshot(run, request)
}

func heldTailSnapshot(run stepmodel.RunSummary, request apicontract.RunLogsArgs) bool {
	return tailSnapshot(request) && slices.ContainsFunc(run.Steps, heldTailStep)
}

func heldTailStep(step stepmodel.RunStep) bool {
	return step.Status == stepmodel.StepHeld || step.Status == stepmodel.StepUnknown
}

func advanceLogCursor(logs apicontract.LogResult, cursor *logCursor) error {
	if logs.Meta.HasMore && cursor.offset != nil && *cursor.offset == logs.Meta.NextByteOffset {
		return flowError("log_cursor", nil)
	}
	next := logs.Meta.NextByteOffset
	cursor.offset = &next
	return nil
}

func logPageDetail(logs apicontract.LogResult) string {
	if (logs.Meta.LivePreview || logs.Meta.Tail && !logs.Meta.Follow && strings.HasPrefix(logs.Meta.Reason, "Live log ")) && logs.Meta.Detail != "" {
		return logs.Meta.Reason + "\n" + logs.Meta.Detail
	}
	if strings.HasPrefix(logs.Meta.Detail, "Earlier failure lines:\n") || strings.Contains(logs.Meta.Detail, "Failure search: oberth log ") {
		return logs.Meta.Detail
	}
	return ""
}

func (s *flowSession) tailFailureSearch(logs apicontract.LogResult) error {
	_, command, found := strings.Cut(logs.Meta.Detail, "Failure search: ")
	if !found {
		return nil
	}
	return s.fact("Failure search: %s", command)
}
