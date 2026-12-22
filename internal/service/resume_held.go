package service

import (
	"cmp"
	"context"
	"fmt"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func holdCycleIntent(r stateport.Run, h model.LiveHold, op string) stateport.HoldAction {
	return stateport.HoldAction{PatchOnly: h.PatchOnly, HeldSince: h.HeldSince, OfferedAt: h.OfferedAt, OpenBy: h.OpenBy, TTLSeconds: h.SecondsAfterOpen, RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: op, NativeUID: r.Origin.NativeUID(), Generation: h.Generation, RestartCount: h.RestartCount}}
}
func heldResumeRefusal(reason, remedy string) error {
	return publicerr.New(publicerr.InvalidTransition, reason, remedy, nil)
}

// secretStepPush lets a hold repair reach a secret step only for an
// identity that may push to the run's ref: a patch must not reach a secret
// step its author could not reach by pushing a commit.
func (s *Service) secretStepPush(a actor.Actor, r stateport.Run) func(context.Context) error {
	return func(ctx context.Context) error {
		_, _, _, err := s.refPush(ctx, a, r.Repo, r.Ref)
		if err == nil || ctx.Err() != nil {
			return err
		}
		switch publicerr.Classify(err).Code() {
		case publicerr.Forbidden, publicerr.NotFound, publicerr.InvalidTransition:
		default:
			return err // An unavailable check is no refusal and keeps its own words.
		}
		problem := publicerr.New(publicerr.InvalidTransition, model.HoldSecretStepReason, remedySecretStepPush, err)
		problem.Detail = "A secret step runs after this one, and this identity may not push to " + r.Ref + "."
		return problem
	}
}

const remedySecretStepPush = "Ask an identity that may push to this ref to repair the hold, or release it."

func (s *Service) resumeHeld(ctx context.Context, a actor.Actor, r stateport.Run, q apicontract.RunResumeArgs) (out apicontract.ResumeResult, resultErr error) {
	refusal := stateport.HoldRefusal{RunID: r.ID}
	target := model.HeldNotice{Step: q.Step, PodUID: q.PodUID}
	defer func() {
		if resultErr == nil {
			out.OtherOpenHolds = s.otherOpenHolds(ctx, r, target)
		} else if out.Cycle == 0 {
			refusal.Resume = true
			resultErr = s.recordHoldRefusal(ctx, stateport.Action{Actor: a.Identity}, refusal, resultErr)
		}
	}()
	out = apicontract.ResumeResult{Run: r.ID, Mode: "held"}
	if mixedCommitResume(q) {
		if h, err := s.heldForResume(ctx, r, q.Step); err == nil {
			refusal = holdRefusal(r, h)
		}
		return out, heldResumeRefusal("commit excludes patch and from_step", remedyHoldCommit)
	}
	if result, found, err := s.continueHeldResume(ctx, r, q); found || err != nil {
		return result, err
	}

	r, err := s.c.Runs.Run(ctx, r.ID)
	if err != nil {
		return out, err
	}
	h, err := s.heldForResume(ctx, r, q.Step)
	if err != nil {
		return out, err
	}
	refusal, target = holdRefusal(r, h), h.HeldNotice
	if err = checkHoldTarget(h, q); err != nil {
		return out, err
	}
	if err = s.ReconcileHold(ctx, h); err != nil {
		return out, err
	}
	attempt := heldResumeAttempt{service: s, actor: a.Identity, caller: a, intent: heldResumeIntent(r, h, q.Note)}
	attempt.intent.FromStep, attempt.intent.Flake = q.FromStep, q.Flake
	resume := HoldResumption{ExportNote: func(note string) { out.Detail = note }, Patch: q.Patch, FromStep: q.FromStep, BeforeResume: attempt.reserve, BeforeDispatch: attempt.dispatch, SecretPush: s.secretStepPush(a, r)}
	if err = attempt.prepareCommit(ctx, r, q.Commit, &resume); err != nil {
		return out, err
	}
	err = s.c.Holds.Resume(ctx, r, h, resume)
	out.Cycle = attempt.sequence
	return out, attempt.result(ctx, holdLease{run: r, hold: h}, err)
}

func mixedCommitResume(q apicontract.RunResumeArgs) bool {
	return q.Commit != "" && (q.Patch != "" || q.FromStep != "")
}

func checkHoldTarget(h model.LiveHold, q apicontract.RunResumeArgs) error {
	if h.Generation != q.HoldGeneration {
		return heldResumeRefusal("hold generation changed", model.HoldRetryRemedy)
	}
	if h.PodUID != q.PodUID {
		return heldResumeRefusal("hold pod changed", model.HoldRetryRemedy)
	}
	return nil
}

func heldResumeIntent(r stateport.Run, h model.LiveHold, note string) stateport.HoldAction {
	intent := holdCycleIntent(r, h, "reserve")
	intent.Note = stateport.AssistNote(note)
	if h.OriginalExit > 0 && h.OriginalExit <= 255 {
		intent.FailedExit = new(h.OriginalExit)
	}
	return intent
}
func (s *Service) checkpointHold(ctx context.Context, actor string, lease holdLease, result stateport.AssistCycleChange) error {
	r, h := lease.run, lease.hold
	current, err := s.c.Runs.LookupRun(ctx, nil, r.ID)
	if err != nil {
		return err
	}
	q := holdCycleIntent(current, h, "checkpoint")
	q.Cycle.Cause, q.Cycle.Exit = result.Cause, result.Exit
	q.Cycle.ExecSHA256 = result.ExecSHA256
	q.Cycle.ExecID = result.ExecID
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: actor}, q)
}

// ReconcileHold records helper receipts before observing the newer generation.
func (s *Service) ReconcileHold(ctx context.Context, h model.LiveHold) error {
	r, cycle, err := s.openHoldCycle(ctx, h)
	if err != nil || cycle.Sequence == 0 {
		return err
	}
	if result, ok := heldCycleResult(h, cycle); ok {
		if result.Outcome == "expired" && stepmodel.HoldExpiryReason(h.ClockReason) {
			cycle.Cause = h.ClockReason
		}
		return s.finishHoldCycle(ctx, heldCycleEnd{cycle: cycle, result: result, nextHold: reheldNotice(h, cycle)})
	}
	switch h.State {
	case "rerunning":
		return s.observeRerun(ctx, r, h, cycle)
	case "held":
		if h.Generation > cycle.Generation {
			return s.passHoldCycle(ctx, h, cycle)
		}
	}
	return nil
}

func (s *Service) openHoldCycle(ctx context.Context, h model.LiveHold) (stateport.Run, model.AssistCycle, error) {
	r, err := s.c.Runs.LookupRun(ctx, nil, h.RunID)
	if err != nil {
		return r, model.AssistCycle{}, err
	}
	cycle, err := s.c.HoldStore.OpenAssistCycle(ctx, r.ID, h.NodeID)
	if err != nil || cycle.NativeUID != r.Origin.NativeUID() {
		return r, model.AssistCycle{}, err
	}
	return r, cycle, nil
}

// reconcileReceipt keeps the saved result of a resumed command when its Pod is lost later.
func (s *Service) reconcileReceipt(ctx context.Context, h model.LiveHold) error {
	_, cycle, err := s.openHoldCycle(ctx, h)
	if err != nil || cycle.Sequence == 0 || cycle.PodUID != h.PodUID {
		return err
	}
	result, ok := cycleReceipt(h, cycle)
	if !ok {
		return nil
	}
	return s.finishHoldCycle(ctx, heldCycleEnd{cycle: cycle, result: result})
}

// passHoldCycle closes an older generation whose receipt is gone.
func (s *Service) passHoldCycle(ctx context.Context, h model.LiveHold, cycle model.AssistCycle) error {
	current, err := s.c.Runs.LookupRun(ctx, nil, cycle.RunID)
	if err != nil {
		return err
	}
	next := reheldNotice(h, cycle)
	events, err := s.resumedEnd(ctx, current, cycle, model.HoldEnd{HeldAgain: next != nil})
	if err != nil {
		return err
	}
	events, err = s.appendReheldEvent(ctx, events, next)
	if err != nil {
		return err
	}
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: "native", Events: events}, holdCycleIntent(current, h, "observe"))
}

// A consecutive generation in the same Pod proves the resumed command failed.
func reheldNotice(h model.LiveHold, cycle model.AssistCycle) *model.HeldNotice {
	if h.State == "held" && h.PodUID == cycle.PodUID && h.Generation == cycle.Generation+1 && h.BoundTo(cycle.RunID) && !h.HeldSince.IsZero() && !h.ResumePending() {
		return new(h.Notice())
	}
	return nil
}

// Write the successor with the end before a channel relies on it for the result.
func (s *Service) appendReheldEvent(ctx context.Context, events []stateport.EventWrite, next *model.HeldNotice) ([]stateport.EventWrite, error) {
	if len(events) == 0 || next == nil {
		return events, nil
	}
	event, err := s.heldEvent(ctx, *next)
	if err != nil {
		return nil, err
	}
	return append(events, event), nil
}

func (s *Service) observeRerun(ctx context.Context, r stateport.Run, h model.LiveHold, cycle model.AssistCycle) error {
	if h.AvailabilityUnknown || h.PodUID != cycle.PodUID || h.Generation != cycle.Generation || cycle.Cause != "dispatch_unknown" {
		return nil
	}
	q := holdCycleIntent(r, h, "observe")
	q.Cycle.Cause = "dispatch_unknown"
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: "native"}, q)
}

type heldCycleEnd struct {
	cycle    model.AssistCycle
	result   model.HoldResult
	nextHold *model.HeldNotice
}

// proved: only a generation-bound native rerun receipt proves an uncertain dispatch.
func (e heldCycleEnd) proved() bool {
	return e.result.Generation == e.cycle.Generation && e.result.OperationID == fmt.Sprintf("cycle-%d", e.cycle.Sequence) && (e.result.Outcome == "passed" || e.result.Outcome == "failed")
}

func cycleFinishIntent(r stateport.Run, cycle model.AssistCycle) stateport.HoldAction {
	return holdCycleIntent(r, model.LiveHold{HeldNotice: model.HeldNotice{Step: cycle.Step, NodeID: cycle.NodeID, PodUID: cycle.PodUID, Generation: cycle.Generation}}, "finish")
}

// resumedEnd is the one end of a resumed hold. It is written when the result is
// known, or known to be lost. Without a dispatched resume nothing ended here.
func (s *Service) resumedEnd(ctx context.Context, r stateport.Run, cycle model.AssistCycle, end model.HoldEnd) ([]stateport.EventWrite, error) {
	q := cycleFinishIntent(r, cycle)
	record, err := s.c.HoldStore.HoldRecord(ctx, q)
	if err != nil || !record.Dispatched {
		return nil, err
	}
	end.Outcome = cmp.Or(stepmodel.HoldEndOutcome(end.Outcome), stepmodel.HoldResumed)
	event, err := s.holdEndEvent(ctx, r, q, end)
	if err != nil {
		return nil, err
	}
	return []stateport.EventWrite{event}, nil
}

func (s *Service) finishHoldCycle(ctx context.Context, e heldCycleEnd) error {
	cycle, result := e.cycle, e.result
	current, err := s.c.Runs.LookupRun(ctx, nil, cycle.RunID)
	if err != nil {
		return err
	}
	q := cycleFinishIntent(current, cycle)
	q.Cycle.Outcome = result.Outcome
	if result.Outcome == "expired" && stepmodel.HoldExpiryReason(cycle.Cause) {
		q.Cycle.Cause = cycle.Cause
	}
	if result.Outcome == "passed" || result.Outcome == "failed" {
		q.Cycle.Exit = new(result.ExitCode)
	}
	action := stateport.Action{Actor: "native"}
	// Commit the end with cycle closure so a restart cannot strand the fact.
	end := model.HoldEnd{Outcome: result.Outcome, Reason: q.Cycle.Cause, HeldAgain: e.nextHold != nil}
	if e.proved() {
		end.Outcome = stepmodel.HoldEndOutcome(result.Outcome)
		event, err := s.holdEndEvent(ctx, current, q, end)
		if err != nil {
			return err
		}
		action.Events = []stateport.EventWrite{event}
	} else if action.Events, err = s.resumedEnd(ctx, current, cycle, end); err != nil {
		return err
	}
	if action.Events, err = s.appendReheldEvent(ctx, action.Events, e.nextHold); err != nil {
		return err
	}
	return s.c.HoldStore.Assist(ctx, action, q)
}

func heldCycleResult(h model.LiveHold, cycle model.AssistCycle) (model.HoldResult, bool) {
	if h.PodUID != "" && cycle.PodUID != h.PodUID {
		return replacementHoldResult(h, cycle)
	}
	if receipt, ok := cycleReceipt(h, cycle); ok {
		return receipt, true
	}
	if h.Generation != 0 && h.Generation != cycle.Generation {
		return model.HoldResult{}, false
	}
	switch h.State {
	case "passed", "failed", "unknown", "lost", "expired":
		return model.HoldResult{Outcome: h.State, ExitCode: h.OriginalExit}, true
	}
	return model.HoldResult{}, false
}

func cycleReceipt(h model.LiveHold, cycle model.AssistCycle) (model.HoldResult, bool) {
	for _, receipt := range h.Results {
		if receipt.Generation == cycle.Generation && receipt.OperationID == fmt.Sprintf("cycle-%d", cycle.Sequence) {
			return receipt, true
		}
	}
	return model.HoldResult{}, false
}

func replacementHoldResult(h model.LiveHold, cycle model.AssistCycle) (model.HoldResult, bool) {
	if h.RestartCycle != cycle.Sequence || h.NativeUID != cycle.NativeUID {
		return model.HoldResult{Outcome: "lost"}, true
	}
	if h.State == "held" && !h.AvailabilityUnknown {
		return model.HoldResult{Outcome: "failed", ExitCode: h.OriginalExit}, true
	}
	return model.HoldResult{}, false
}

func (s *Service) acceptHeldCycle(ctx context.Context, actor string, intent stateport.HoldAction) (model.AssistCycle, error) {
	release, err := s.acquire(ctx, "hold:"+intent.RunID)
	if err != nil {
		return model.AssistCycle{}, err
	}
	defer release()
	current, err := s.c.Runs.LookupRun(ctx, nil, intent.RunID)
	if err != nil {
		return model.AssistCycle{}, err
	}
	intent.Revision = current.Revision
	if err = s.c.HoldStore.Assist(ctx, stateport.Action{Actor: actor}, intent); err != nil {
		return model.AssistCycle{}, err
	}
	return s.c.HoldStore.AssistCycle(ctx, intent)
}

func runResumeRefusal(r stateport.Run, reason string) error {
	if r.Origin.AssistRequested && (r.Status == stepmodel.RunQueued || r.Status == stepmodel.RunRunning) {
		return publicerr.New(publicerr.InvalidTransition, reason, model.HoldAbandonRemedy, nil)
	}
	return resumeRefusal(reason)
}

func (s *Service) continueHeldResume(ctx context.Context, r stateport.Run, q apicontract.RunResumeArgs) (apicontract.ResumeResult, bool, error) {
	if q.FromStep == "" {
		return apicontract.ResumeResult{}, false, nil
	}
	pending, ok := s.c.Holds.(interface {
		ContinueResume(context.Context, stateport.Run, apicontract.RunResumeArgs) (apicontract.ResumeResult, bool, error)
	})
	if !ok {
		return apicontract.ResumeResult{}, false, nil
	}
	return pending.ContinueResume(ctx, r, q)
}
