package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
)

// Held tails are finite snapshots. Live previews never enter retained cursor space.
func (s *flowSession) tailStepLog(request apicontract.RunLogsArgs, step stepmodel.RunStep, run stepmodel.RunSummary) (stepmodel.RunSummary, error) {
	var cursor logCursor
	tail := tailSnapshot(request) && !logRunFinished(run)
	for {
		logs, err := s.currentLogPage(&request, &cursor)
		if err != nil {
			return stepmodel.RunSummary{}, err
		}
		if logs == nil {
			continue
		}
		if s.beginTailSource(&request, *logs, step, tail) {
			return s.tailLiveSource(request, step, &cursor)
		}
		run, err := s.logStatus(*logs, request.ID, &cursor)
		if err != nil {
			return run, err
		}
		if logs.Meta.LivePreview || !logs.Meta.HasMore {
			return run, s.finishTailStep(*logs, &cursor, run, step)
		}
		if err := advanceLogCursor(*logs, &cursor); err != nil {
			return run, err
		}
	}
}

func (s *flowSession) beginTailSource(request *apicontract.RunLogsArgs, logs apicontract.LogResult, step stepmodel.RunStep, tail bool) bool {
	if !tail || s.options.json || step.Status != stepmodel.StepRunning || !logs.Meta.Follow || logs.Meta.LivePreview || len(logs.Containers) != 1 {
		return false
	}
	selectLogSource(request, logs, 0)
	request.Tail = new(true)
	return true
}

func (s *flowSession) finishTailStep(logs apicontract.LogResult, cursor *logCursor, run stepmodel.RunSummary, step stepmodel.RunStep) error {
	if err := s.finishLogStep(logs, cursor, run, step.Path); err != nil {
		return err
	}
	if step.Status == stepmodel.StepRunning && (logs.Content != "" || logReason(logs) != "step is running") {
		return s.fact("step is running")
	}
	return nil
}

// Drain a finite source to EOF, keeping only the requested tail.
func (s *flowSession) tailLiveSource(request apicontract.RunLogsArgs, step stepmodel.RunStep, cursor *logCursor) (stepmodel.RunSummary, error) {
	defer func() { s.closeLogSource(request) }()
	limit := *request.Limit
	request.Limit = new(10000)
	content := ""
	for {
		logs, err := s.tailSourcePage(&request, cursor, &content)
		if err != nil {
			return stepmodel.RunSummary{}, err
		}
		if logs == nil {
			continue
		}
		lines := strings.SplitAfter(content+logs.Content, "\n")
		if lines[len(lines)-1] == "" {
			lines = lines[:len(lines)-1]
		}
		content = strings.Join(lines[max(0, len(lines)-limit):], "")
		if logs.Meta.Follow || logs.Meta.HasMore {
			continue
		}
		logs.Content = content
		run, err := s.logStatus(*logs, request.ID, cursor)
		if err == nil {
			err = s.endLogLine(cursor)
		}
		if err == nil && content == "" && !logStepFinished(run, step.Path) {
			err = s.fact("Step is running; no output yet.")
		}
		return run, err
	}
}

func (s *flowSession) tailSourcePage(request *apicontract.RunLogsArgs, cursor *logCursor, content *string) (*apicontract.LogResult, error) {
	logs, changed, err := s.readFollowPage(request, cursor)
	if changed {
		*content = ""
	}
	if err != nil || logs == nil {
		return logs, err
	}
	if request.SourceGeneration != nil && *request.SourceGeneration != logs.Meta.FollowGeneration {
		*content = ""
	}
	return logs, advanceFollowCursor(request, *logs, cursor)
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
	if (logs.Meta.LivePreview || !logs.Meta.Follow && strings.HasPrefix(logs.Meta.Reason, "Live log ")) && logs.Meta.Detail != "" {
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
