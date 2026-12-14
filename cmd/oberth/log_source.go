package main

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"time"
)

func beginSourceFollow(request *apicontract.RunLogsArgs, logs apicontract.LogResult, step stepmodel.RunStep, runActive, finished bool) bool {
	if !runActive || !finished && step.Status != stepmodel.StepRunning && step.Status != stepmodel.StepPending && step.Status != stepmodel.StepHeld || request.SourceOffset != nil || !logs.Meta.Follow || len(logs.Containers) != 1 {
		return false
	}
	if logs.Meta.Tail {
		return true // Drain forward retained pages before entering native cursor space.
	}
	source := logs.Containers[0]
	request.NodeID, request.Container = source.NodeID, source.Container
	request.Raw, request.Tail, request.ByteOffset = false, new(false), nil
	request.SourceOffset = new(logs.Meta.FollowSkipBytes)
	request.SourceGeneration = new(logs.Meta.FollowGeneration)
	return true
}

func logStepHeld(run stepmodel.RunSummary, path string) bool {
	for _, step := range run.Steps {
		if step.Path == path {
			return step.Status == stepmodel.StepHeld
		}
	}
	return false
}

func (s *flowSession) finishHeldFollow(logs apicontract.LogResult, cursor *logCursor, run stepmodel.RunSummary, path string) error {
	if err := s.endLogLine(cursor); err != nil {
		return err
	}
	if err := s.printLogUsage(logs.Usage); err != nil {
		return err
	}
	return s.fact("%s", logHeldReason(run, path))
}

func logHeldReason(run stepmodel.RunSummary, path string) string {
	for _, step := range run.Steps {
		if step.Path == path && step.DisplayReason != "" {
			return step.DisplayReason
		}
	}
	return stepmodel.ReasonHeld
}

func (s *flowSession) followLogStatus(request *apicontract.RunLogsArgs, logs apicontract.LogResult, cursor *logCursor, path string) (stepmodel.RunSummary, bool, error) {
	run, err := s.logStatus(logs, request.ID, cursor)
	if err != nil {
		return run, false, err
	}
	if err := s.announceRunningLog(logs, run, path, cursor); err != nil {
		return run, false, err
	}
	changed := request.SourceGeneration != nil && *request.SourceGeneration != logs.Meta.FollowGeneration
	if err := advanceFollowCursor(request, logs, cursor); err != nil {
		return run, false, err
	}
	previous := *request
	more := moreFollowPages(request, logs, cursor, run, path)
	if more && previous.SourceUID != request.SourceUID {
		s.closeLogSource(previous)
		changed = true
	}
	if changed {
		err = s.announceLogRestart(cursor)
	}
	return run, more, err
}

func followingHeld(step stepmodel.RunStep, run stepmodel.RunSummary, logs apicontract.LogResult) bool {
	return step.Status != stepmodel.StepHeld && !logs.Meta.Copying && logStepHeld(run, step.Path) && (!logs.Meta.Follow || logs.Meta.SourceUID == "")
}

func moreFollowPages(request *apicontract.RunLogsArgs, logs apicontract.LogResult, cursor *logCursor, run stepmodel.RunSummary, path string) bool {
	if logs.Meta.HasMore {
		return true
	}
	if request.SourceOffset == nil || logs.Meta.Follow || logs.Meta.Copying {
		return false
	}
	for _, step := range run.Steps {
		if step.Path != path || len(step.Attempts) == 0 {
			continue
		}
		node := step.Attempts[len(step.Attempts)-1].NodeID
		if node == "" || node == request.NodeID {
			return false
		}
		request.NodeID, request.Container, request.Raw = node, "", true
		request.SourceOffset, request.SourceUID, request.SourceGeneration = nil, "", nil
		request.ByteOffset, cursor.offset, cursor.selection, cursor.followTail = nil, nil, "", false
		return true
	}
	return false
}

func (s *flowSession) closeLogSource(request apicontract.RunLogsArgs) {
	if request.SourceUID == "" || request.SourceOffset == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(s.ctx), 5*time.Second)
	defer cancel()
	cleanup := *s
	cleanup.ctx = ctx
	request.SourceClose = true
	var ignored apicontract.LogResult
	_ = cleanup.invokeLog("run_logs", request, &ignored)
}

func (s *flowSession) currentFollowPage(request *apicontract.RunLogsArgs, cursor *logCursor) (*apicontract.LogResult, error) {
	if cursor.offset == nil {
		request.Tail = new(cursor.followTail)
	}
	logs, err := s.currentLogPage(request, cursor)
	if err == nil || request.SourceOffset == nil {
		return logs, err
	}
	p := publicerr.Classify(err)
	if p.Code() != publicerr.Conflict {
		return nil, err
	}
	switch p.ID {
	case "log_source_expired":
		if request.SourceUID == "" {
			return nil, err
		}
		request.SourceUID = ""
		return nil, nil
	case "log_source_identity":
		if request.SourceUID == "" {
			return nil, err
		}
		s.closeLogSource(*request)
		request.SourceUID = ""
	case "log_source_changed":
		if request.SourceGeneration == nil && *request.SourceOffset == 0 {
			return nil, err
		}
	default:
		return nil, err
	}

	request.SourceOffset, request.SourceGeneration = new(int64(0)), nil
	return nil, s.announceLogRestart(cursor)
}

func (s *flowSession) announceLogRestart(cursor *logCursor) error {
	if s.options.json {
		return nil
	}
	if err := s.endLogLine(cursor); err != nil {
		return err
	}
	return s.fact("Log source changed; output starts again.")
}

func (s *flowSession) waitHeldLog(logs apicontract.LogResult, cursor *logCursor, run stepmodel.RunSummary, path string) (stepmodel.RunSummary, error) {
	if err := s.finishHeldFollow(logs, cursor, run, path); err != nil {
		return run, err
	}
	for logStepHeld(run, path) && !logRunFinished(run) {
		var err error
		run, err = s.waitLogRun(run.ID, time.Time{})
		if err != nil {
			return run, err
		}
	}
	return run, nil
}

func heldFollowSnapshot(step stepmodel.RunStep, request apicontract.RunLogsArgs, logs apicontract.LogResult) bool {
	return step.Status == stepmodel.StepHeld && request.SourceOffset != nil && !logs.Meta.Follow && !logs.Meta.Copying
}

func (s *flowSession) finishFollowPage(logs apicontract.LogResult, cursor *logCursor, run stepmodel.RunSummary, step stepmodel.RunStep) (bool, error) {
	if !cursor.followRun && followingHeld(step, run, logs) {
		return true, s.finishHeldFollow(logs, cursor, run, step.Path)
	}
	if logOutputFinished(run, step.Path, logs.Meta, cursor.runWasActive) {
		return true, s.finishLogStep(logs, cursor, run, step.Path)
	}
	cursor.runWasActive = cursor.runWasActive && !logRunFinished(run)
	return false, s.app.config.WaitFor(s.ctx, time.Second)
}
