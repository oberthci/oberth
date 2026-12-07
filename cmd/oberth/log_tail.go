package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"time"
)

// Held tails are finite snapshots. Ordinary running steps wait for capture.
// Live previews never enter retained cursor space.
func (s *flowSession) tailStepLog(request apicontract.RunLogsArgs, step stepmodel.RunStep) (stepmodel.RunSummary, error) {
	var cursor logCursor
	for {
		logs, err := s.currentLogPage(request, &cursor)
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
		if !logs.Meta.LivePreview && !logs.Meta.HasMore && !logOutputFinished(run, step.Path, logs.Meta) {
			if err := s.waitTailCapture(*logs, run, step.Path, &cursor); err != nil {
				return run, err
			}
			continue
		}
		if logs.Meta.LivePreview || !logs.Meta.HasMore {
			return run, s.finishLogStep(*logs, &cursor, run, step.Path)
		}
		if err := advanceLogCursor(*logs, &cursor); err != nil {
			return run, err
		}
	}
}

func (s *flowSession) waitTailCapture(logs apicontract.LogResult, run stepmodel.RunSummary, path string, cursor *logCursor) error {
	// Keep the initial tail window until capture exists; then retain progress.
	if logs.Meta.Bytes > 0 {
		if err := advanceLogCursor(logs, cursor); err != nil {
			return err
		}
	}
	if err := s.announceRunningLog(logs, run, path, cursor); err != nil {
		return err
	}
	return s.app.config.WaitFor(s.ctx, time.Second)
}

func tailSnapshot(request apicontract.RunLogsArgs) bool { return request.Tail != nil && *request.Tail }

func logSelectionFinished(run stepmodel.RunSummary, request apicontract.RunLogsArgs) bool {
	return logRunFinished(run) || request.Step != "" || tailSnapshot(request)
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
	if logs.Meta.LivePreview && logs.Meta.Detail != "" {
		return logs.Meta.Reason + "\n" + logs.Meta.Detail
	}
	return logs.Meta.Detail
}
