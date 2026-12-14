package main

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
	"time"
)

func beginSourceFollow(request *apicontract.RunLogsArgs, logs apicontract.LogResult, step stepmodel.RunStep, finished bool) bool {
	if !finished && step.Status != stepmodel.StepRunning && step.Status != stepmodel.StepPending && step.Status != stepmodel.StepHeld || request.SourceOffset != nil || !logs.Meta.Follow || len(logs.Containers) != 1 {
		return false
	}
	if logs.Meta.Tail {
		return true // Drain forward retained pages before entering native cursor space.
	}
	selectLogSource(request, logs, logs.Meta.FollowSkipBytes)
	return true
}

func selectLogSource(request *apicontract.RunLogsArgs, logs apicontract.LogResult, offset int64) {
	source := logs.Containers[0]
	request.NodeID, request.Container = source.NodeID, source.Container
	request.Raw, request.Tail, request.ByteOffset = false, new(false), nil
	request.SourceOffset = new(offset)
	request.SourceGeneration = new(logs.Meta.FollowGeneration)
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
	more := moreFollowPages(request, logs, run, path)
	if previous.NodeID != request.NodeID {
		cursor.offset, cursor.selection, cursor.followTail = nil, "", false
	}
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

func moreFollowPages(request *apicontract.RunLogsArgs, logs apicontract.LogResult, run stepmodel.RunSummary, path string) bool {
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
		request.ByteOffset = nil
		return true
	}
	return false
}

func (s *flowSession) nextFollowLogPage(request *apicontract.RunLogsArgs, cursor *logCursor, step stepmodel.RunStep, runActive bool) (*apicontract.LogResult, stepmodel.RunSummary, error) {
	logs, err := s.currentFollowPage(request, cursor)
	if err != nil || logs == nil {
		return logs, stepmodel.RunSummary{}, err
	}
	run, more, err := s.followLogStatus(request, *logs, cursor, step.Path)
	if err != nil {
		return nil, run, err
	}
	if more {
		cursor.heldReads = 0
		return nil, run, nil
	}
	current := currentLogStep(run, step)
	if runActive && beginSourceFollow(request, *logs, current, logStepFinished(run, step.Path)) {
		cursor.heldReads = 0
		return nil, run, nil
	}
	return logs, run, nil
}

func currentLogStep(run stepmodel.RunSummary, previous stepmodel.RunStep) stepmodel.RunStep {
	for _, step := range run.Steps {
		if step.Path == previous.Path {
			return step
		}
	}
	return previous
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
	s.remote, s.resolved, s.readIdentity = cleanup.remote, cleanup.resolved, cleanup.readIdentity
}

func (s *flowSession) currentFollowPage(request *apicontract.RunLogsArgs, cursor *logCursor) (*apicontract.LogResult, error) {
	logs, changed, err := s.readFollowPage(request, cursor)
	if err == nil && changed {
		err = s.announceLogRestart(cursor)
	}
	return logs, err
}

func (s *flowSession) readFollowPage(request *apicontract.RunLogsArgs, cursor *logCursor) (*apicontract.LogResult, bool, error) {
	if cursor.offset == nil && request.SourceOffset == nil {
		request.Tail = new(cursor.followTail)
	}
	logs, err := s.currentLogPage(request, cursor)
	if err == nil || request.SourceOffset == nil {
		return logs, false, err
	}
	p := publicerr.Classify(err)
	if p.Code() != publicerr.Conflict {
		return nil, false, err
	}
	switch p.ID {
	case "log_source_expired", "log_source_identity":
		if request.SourceUID == "" {
			return nil, false, err
		}
		if p.ID == "log_source_expired" {
			request.SourceUID = ""
			return nil, false, nil
		}
		s.closeLogSource(*request)
		request.SourceUID = ""
	case "log_source_changed":
		if request.SourceGeneration == nil && *request.SourceOffset == 0 {
			return nil, false, err
		}
	default:
		return nil, false, err
	}

	request.SourceOffset, request.SourceGeneration = new(int64(0)), nil
	return nil, true, nil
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
