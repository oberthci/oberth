package main

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
	"time"
)

func (s *flowSession) logRunInfo(id string) (stepmodel.RunSummary, error) {
	// A log command follows one run; terminal state stays fixed while pages drain.
	if s.logFinalRun != nil {
		s.last = s.logFinalRecord
		return *s.logFinalRun, nil
	}
	var result stepmodel.RunSummary
	request := apicontract.RunGetArgs{ID: id, View: "full"}
	for {
		var page stepmodel.RunSummary
		if err := s.invokeLog("run_get", request, &page); err != nil {
			return result, err
		}
		s.logRunActive = !logRunFinished(page)
		steps := append(result.Steps, page.Steps...)
		page.Steps = steps
		result = page
		if page.NextStepOffset == nil {
			if logRunFinished(result) {
				s.logFinalRun = &result
				s.logFinalRecord = s.last
			}
			return result, nil
		}
		if *page.NextStepOffset <= request.StepOffset {
			return result, flowError("contract", nil)
		}
		request.StepOffset = *page.NextStepOffset
	}
}

type logSelection struct {
	waitingSince time.Time
	shown        map[string]bool
	snapshot     bool
	followRun    bool
	waiting      bool
}

func (s *flowSession) logPlannedSteps(request apicontract.RunLogsArgs) error {
	run, err := s.logRunInfo(request.ID)
	if err != nil {
		return err
	}
	selection := logSelection{shown: map[string]bool{}, followRun: followWholeRun(request, run)}
	selection.snapshot = !selection.followRun && s.heldLogSnapshot(run, request)
	if err := s.checkLogStep(request, run); err != nil {
		return err
	}
	selection.waitingSince = s.app.config.Time()
	for {
		step, found := nextLogStep(run.Steps, request.Step, selection.shown)
		if !found && s.logPlanComplete(request, run, selection) {
			return s.logSummary(run)
		}
		if found {
			run, err = s.logSelectedStep(request, step, run, &selection)
			if !selection.waiting {
				selection.waitingSince = s.app.config.Time()
			}
		} else {
			run, err = s.waitLogRun(request.ID, selection.waitingSince)
		}
		if err != nil {
			return err
		}
		if s.heldTailComplete(selection, run, request) {
			return s.logSummary(run)
		}
	}
}

func (s *flowSession) logPlanComplete(request apicontract.RunLogsArgs, run stepmodel.RunSummary, selection logSelection) bool {
	return selection.snapshot || tailSnapshot(request) && !s.logFollow || logSelectionFinished(run, request)
}

func (s *flowSession) logSummary(run stepmodel.RunSummary) error {
	for _, caveat := range s.logTimingCaveats {
		if err := s.fact("%s", caveat); err != nil {
			return err
		}
	}
	result := string(run.Status)
	if run.DisplayReason != "" {
		reason := displayReason(s.app.out, run.DisplayReason)
		if reason == result || strings.HasPrefix(reason, result+" ") {
			result = reason
		} else {
			result += " · " + reason
		}
	}
	if err := s.fact("run: %s\nresult: %s", run.ID, result); err != nil {
		return err
	}
	return s.showNext(nextStepText(run.Next))
}

func followWholeRun(request apicontract.RunLogsArgs, run stepmodel.RunSummary) bool {
	return request.Step == "" && !tailSnapshot(request) && !logRunFinished(run)
}

func (s *flowSession) logSelectedStep(request apicontract.RunLogsArgs, step stepmodel.RunStep, run stepmodel.RunSummary, selection *logSelection) (stepmodel.RunSummary, error) {
	if selection.followRun {
		_, available := stepLogRequest(request, step)
		if !available {
			return run, s.wholeRunStepNotice(step, selection)
		}
		if selection.waiting && logStepNotStarted(step) && !logRunFinished(run) {
			return s.waitLogRun(request.ID, selection.waitingSince)
		}
	}
	next, err := s.printLogStep(request, step, run, selection)
	if selection.followRun && unstartedLogReply(err) {
		selection.waiting = true
		if logRunFinished(run) {
			return run, s.wholeRunStepNotice(step, selection)
		}
		return s.waitLogRun(request.ID, selection.waitingSince)
	}
	selection.waiting = false
	return next, err
}

func (s *flowSession) wholeRunStepNotice(step stepmodel.RunStep, selection *logSelection) error {
	selection.shown[step.Path], selection.waiting = true, false
	notice := "step not started"
	if step.Status == stepmodel.StepSkipped {
		notice = "step skipped"
	}
	return s.fact("%s: %s", step.Name, notice)
}

func (s *flowSession) printLogStep(request apicontract.RunLogsArgs, step stepmodel.RunStep, run stepmodel.RunSummary, selection *logSelection) (stepmodel.RunSummary, error) {
	read, available := stepLogRequest(request, step)
	if !selection.followRun {
		if err := s.fact("== %s ==", step.Name); err != nil {
			return run, err
		}
	}
	if !available && selection.snapshot {
		selection.shown[step.Path] = true
		return run, s.unstartedLogNotice(step, run.DisplayReason)
	}
	if available {
		next, err := s.readLogStep(read, step, run, selection)
		if err != nil {

			if selection.snapshot && unstartedLogReply(err) {
				selection.shown[step.Path] = true
				return run, s.unstartedLogNotice(step, run.DisplayReason)
			}
			return run, err
		}
		run = next
	}
	selection.shown[step.Path] = true
	return run, nil
}

func (s *flowSession) waitLogRun(id string, since time.Time) (stepmodel.RunSummary, error) {
	delay := time.Second
	if !since.IsZero() && s.app.config.Time().Sub(since) >= 10*time.Second {
		delay = 3 * time.Second
	}
	if err := s.app.config.WaitFor(s.ctx, delay); err != nil {
		return stepmodel.RunSummary{}, err
	}
	return s.logRunInfo(id)
}

// nextLogStep selects by plan path or by the name `run get` lists for a step.
func nextLogStep(steps []stepmodel.RunStep, selected string, shown map[string]bool) (stepmodel.RunStep, bool) {
	for _, step := range steps {
		if !shown[step.Path] && (selected == "" || step.Path == selected || step.Name == selected) {
			return step, true
		}
	}
	return stepmodel.RunStep{}, false
}

func stepLogRequest(request apicontract.RunLogsArgs, step stepmodel.RunStep) (apicontract.RunLogsArgs, bool) {
	request.Step = step.Path
	if step.Status == stepmodel.StepSkipped && len(step.Attempts) == 0 {
		return request, false
	}
	if step.Path == "" {
		if len(step.Attempts) == 0 || step.Status == stepmodel.StepPending || step.Status == stepmodel.StepQueued {
			request.Step = step.Name
		} else {
			request.NodeID = step.Attempts[len(step.Attempts)-1].NodeID
		}
	}
	return request, true
}

func logStepFinished(run stepmodel.RunSummary, path string) bool {
	if logRunFinished(run) {
		return true
	}
	for _, step := range run.Steps {
		if step.Path == path {
			return step.Status == stepmodel.StepPassed || step.Status == stepmodel.StepFailed || step.Status == stepmodel.StepSkipped
		}
	}
	return false
}

func logRunFinished(run stepmodel.RunSummary) bool {
	return run.Status != stepmodel.RunQueued && run.Status != stepmodel.RunRunning
}

func logContainerKey(logs apicontract.LogResult) string {
	if len(logs.Containers) == 0 {
		return ""
	}
	selected := logs.Containers[0]
	return selected.NodeID + "/" + selected.Container
}

func logOutputFinished(run stepmodel.RunSummary, path string, meta logcontract.Meta, runWasActive bool) bool {
	// A terminal status may override a live hint only after reading a page
	// with completion already observed; an older page can miss the last append.
	return logStepFinished(run, path) && !meta.Copying && (!meta.Follow || !runWasActive && logRunFinished(run) && meta.SourceUID == "")
}

func (s *flowSession) announceRunningLog(logs apicontract.LogResult, run stepmodel.RunSummary, path string, cursor *logCursor) error {
	if logs.Content != "" {
		cursor.announced = true
	}
	if cursor.announced || logRunFinished(run) {
		return nil
	}
	for _, step := range run.Steps {
		if step.Path == path && step.Status == stepmodel.StepRunning {
			cursor.announced = true
			return s.fact("Step is running; output follows here.")
		}
	}
	return nil
}

func (s *flowSession) checkLogStep(request apicontract.RunLogsArgs, run stepmodel.RunSummary) error {
	if request.Step == "" {
		return nil
	}
	if _, found := nextLogStep(run.Steps, request.Step, map[string]bool{}); found {
		return nil
	}
	var logs apicontract.LogResult
	if err := s.invokeLog("run_logs", request, &logs); err != nil {
		return err
	}
	return flowError("contract", nil)
}

// Refuse only when the selected step or attempt has no started history.
func notStartedLog(step stepmodel.RunStep, runReason string) error {
	if !logStepNotStarted(step) {
		return nil
	}
	problem := publicerr.New(publicerr.InvalidTransition, "Step has not started.", "Read the run status and retry the log after the step starts.", nil)
	if reason := logWaitReason(step, runReason); reason != "" {
		problem.Context = []string{"Reason: " + reason}
	}
	return problem
}

func (s *flowSession) readLogStep(request apicontract.RunLogsArgs, step stepmodel.RunStep, run stepmodel.RunSummary, selection *logSelection) (stepmodel.RunSummary, error) {
	if selection.snapshot || !s.logFollow && (tailSnapshot(request) || !selection.followRun && heldTailStep(step)) {
		return s.tailStepLog(request, step, run)
	}
	return s.followStepLog(request, step, !logRunFinished(run), selection)
}

func (s *flowSession) waitWholeRunHeld(cursor *logCursor, run stepmodel.RunSummary, step stepmodel.RunStep) (stepmodel.RunSummary, error) {
	if err := s.endLogLine(cursor); err != nil {
		return run, err
	}
	if err := s.fact("%s: %s; inspect with oberth run get %s", step.Name, logHeldReason(run, step.Path), publicerr.ShellWord(run.ID)); err != nil {
		return run, err
	}
	if err := s.heldLogNext(run.ID, step.Path); err != nil {
		return run, err
	}
	for s.logFollow && logStepHeld(run, step.Path) && !logRunFinished(run) {
		var err error
		run, err = s.waitLogRun(run.ID, time.Time{})
		if err != nil {
			return run, err
		}
	}
	return run, nil
}

// Snapshot presentation follows the authoritative read's refusal, not step state.
func unstartedLogReply(err error) bool {
	p := publicerr.Classify(err)
	return p.Code() == publicerr.InvalidTransition && p.Reason() == "Step has not started."
}

func notStartedLogSelection(steps []stepmodel.RunStep, selector logcontract.Selector, run stateport.Run) error {
	for _, step := range steps {
		selected := selector.StepSet && step.Path == selector.Step
		if selector.NodeID != "" {
			index := slices.IndexFunc(step.Attempts, func(a stepmodel.StepAttempt) bool { return a.NodeID == selector.NodeID })
			if index < 0 {
				continue
			}
			step.Status, step.Attempts = step.Attempts[index].Status, nil
			selected = true
		}
		if selected || selector == (logcontract.Selector{}) && run.Status == stepmodel.RunQueued {
			return notStartedLog(step, run.DisplayReason)
		}
	}
	return nil
}

func logStepNotStarted(step stepmodel.RunStep) bool {
	return (step.Status == stepmodel.StepPending || step.Status == stepmodel.StepQueued) && !slices.ContainsFunc(step.Attempts, func(a stepmodel.StepAttempt) bool {
		return a.Status != stepmodel.StepPending && a.Status != stepmodel.StepQueued
	})
}

func logWaitReason(step stepmodel.RunStep, runReason string) string {
	if step.DisplayReason != "" {
		return step.DisplayReason
	}
	return runReason
}

func (s *flowSession) unstartedLogNotice(step stepmodel.RunStep, runReason string) error {
	notice := "step not started"
	if reason := logWaitReason(step, runReason); reason != "" {
		notice += "\nReason: " + reason
	}
	return s.fact("%s\nRead the run status and retry the log after the step starts.", notice)
}

func (s *flowSession) heldLogSnapshot(run stepmodel.RunSummary, request apicontract.RunLogsArgs) bool {
	return request.Step == "" && !s.logFollow && slices.ContainsFunc(run.Steps, heldTailStep)
}
func (s *flowSession) heldTailComplete(selection logSelection, run stepmodel.RunSummary, request apicontract.RunLogsArgs) bool {
	return !s.logFollow && !selection.snapshot && heldTailSnapshot(run, request)
}

func (s *flowSession) logStatus(logs apicontract.LogResult, id string, cursor *logCursor) (stepmodel.RunSummary, error) {
	var err error
	var run stepmodel.RunSummary
	if !s.options.json {
		if cursor.followRun && cursor.heading != "" {
			if err = s.fact("== %s ==", cursor.heading); err != nil {
				return run, err
			}
			cursor.heading = ""
		}
		if detail := logPageDetail(logs); detail != "" {
			if err = s.fact("%s", detail); err != nil {
				return run, err
			}
		}
		if logs.Content != "" {
			cursor.openLine = !strings.HasSuffix(logs.Content, "\n")
		}
		if _, err = s.app.out.Write([]byte(logs.Content)); err != nil {
			return run, err
		}
	}
	return s.logRunInfo(id)
}

func wholeRunLogHeld(followRun bool, run stepmodel.RunSummary, path string, meta logcontract.Meta) bool {
	return followRun && !logRunFinished(run) && logStepHeld(run, path) && !meta.Copying && (!meta.Follow || meta.SourceUID == "")
}

// A stopped page may lack a held reason after the container becomes unavailable.
// Require consecutive observations so a transient stale hold cannot end a follow.
func (s *flowSession) wholeLogHold(cursor *logCursor, run stepmodel.RunSummary, path string, meta logcontract.Meta) bool {
	if !wholeRunLogHeld(cursor.followRun, run, path, meta) {
		cursor.heldReads = 0
		return false
	}
	if s.logFollow || meta.Reason == logHeldReason(run, path) {
		return true
	}
	if meta.Follow {
		cursor.heldReads = 0
		return false
	}
	cursor.heldReads++
	return cursor.heldReads >= 10
}

func (s *flowSession) pauseLogFollow(cursor *logCursor, run stepmodel.RunSummary, step stepmodel.RunStep) (stepmodel.RunSummary, error) {
	if cursor.followRun {
		return s.waitWholeRunHeld(cursor, run, step)
	}
	return s.waitHeldLog(cursor, run, step.Path)
}

func (s *flowSession) finishRunLogPage(logs apicontract.LogResult, cursor *logCursor, run stepmodel.RunSummary, step stepmodel.RunStep) (bool, error) {
	if cursor.followRun && logRunFinished(run) && logOutputFinished(run, step.Path, logs.Meta, cursor.runWasActive) {
		return true, s.finishLogStep(logs, cursor, run, step.Path)
	}
	return s.finishFollowPage(logs, cursor, run, step)
}
