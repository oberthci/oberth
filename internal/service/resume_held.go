package service

import (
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
	return stateport.HoldAction{RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Revision: r.Revision, Kind: "cycle", Cycle: &stateport.AssistCycleChange{Operation: op, NativeUID: r.Origin.NativeUID(), Generation: h.Generation}}
}
func heldResumeRefusal(reason string) error {
	remedy := "List the run's active holds and retry with the current step and generation, without commit."
	if reason == "hold generation changed" || reason == "hold pod changed" {
		remedy = model.HoldRetryRemedy
	}
	return publicerr.New(publicerr.InvalidTransition, reason, remedy, nil)
}
func (s *Service) resumeHeld(ctx context.Context, a actor.Actor, r stateport.Run, q apicontract.RunResumeArgs) (apicontract.ResumeResult, error) {
	out := apicontract.ResumeResult{Run: r.ID, Mode: "held"}
	if q.Commit != "" {
		return out, heldResumeRefusal("live resume does not accept commit")
	}
	r, err := s.c.Runs.Run(ctx, r.ID)
	if err != nil {
		return out, err
	}
	h, err := s.selectedHold(ctx, r, q.Step)
	if err != nil {
		return out, err
	}
	if h.Generation != q.HoldGeneration {
		return out, heldResumeRefusal("hold generation changed")
	}
	if h.PodUID != q.PodUID {
		return out, heldResumeRefusal("hold pod changed")
	}
	if err = s.ReconcileHold(ctx, h); err != nil {
		return out, err
	}
	before := func(ctx context.Context) (string, error) {
		cycle, err := s.acceptHeldCycle(ctx, a.Identity, h, q.Note)
		if err != nil {
			return "", err
		}
		out.Cycle = cycle.Sequence
		return fmt.Sprintf("cycle-%d", cycle.Sequence), nil
	}
	err = s.c.Holds.Resume(ctx, r, h, HoldResumption{BeforeResume: before})
	if err != nil && out.Cycle != 0 && publicerr.Classify(err).ID != "assist_patch" {
		_ = s.checkpointHold(ctx, a.Identity, holdLease{run: r, hold: h}, stateport.AssistCycleChange{Cause: "dispatch_unknown"})
	}
	return out, err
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
	r, err := s.c.Runs.LookupRun(ctx, nil, h.RunID)
	if err != nil {
		return err
	}
	cycle, err := s.c.HoldStore.OpenAssistCycle(ctx, r.ID, h.NodeID)
	if err != nil {
		return err
	}
	if cycle.Sequence == 0 || cycle.NativeUID != r.Origin.NativeUID() {
		return nil
	}
	if result, ok := heldCycleResult(h, cycle); ok {
		return s.finishHoldCycle(ctx, r, cycle, result)
	}
	switch h.State {
	case "held":
		if h.Generation > cycle.Generation {
			current, err := s.c.Runs.LookupRun(ctx, nil, r.ID)
			if err != nil {
				return err
			}
			return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: "native"}, holdCycleIntent(current, h, "observe"))
		}
	}
	return nil
}
func (s *Service) finishHoldCycle(ctx context.Context, r stateport.Run, cycle model.AssistCycle, result model.HoldResult) error {
	current, err := s.c.Runs.LookupRun(ctx, nil, r.ID)
	if err != nil {
		return err
	}
	h := model.LiveHold{HeldNotice: model.HeldNotice{Step: cycle.Step, NodeID: cycle.NodeID, PodUID: cycle.PodUID, Generation: cycle.Generation}}
	q := holdCycleIntent(current, h, "finish")
	q.Cycle.Outcome = result.Outcome
	if result.Outcome == "passed" || result.Outcome == "failed" {
		q.Cycle.Exit = new(result.ExitCode)
	}
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: "native"}, q)
}

func heldCycleResult(h model.LiveHold, cycle model.AssistCycle) (model.HoldResult, bool) {
	if h.PodUID != "" && cycle.PodUID != h.PodUID {
		return model.HoldResult{Outcome: "lost"}, true
	}
	for _, receipt := range h.Results {
		if receipt.Generation == cycle.Generation && receipt.OperationID == fmt.Sprintf("cycle-%d", cycle.Sequence) {
			return receipt, true
		}
	}
	switch h.State {
	case "passed", "failed", "unknown", "lost", "expired":
		return model.HoldResult{Outcome: h.State, ExitCode: h.OriginalExit}, true
	}
	return model.HoldResult{}, false
}
func (s *Service) acceptHeldCycle(ctx context.Context, actor string, h model.LiveHold, note string) (model.AssistCycle, error) {
	release, err := s.acquire(ctx, "hold:"+h.RunID)
	if err != nil {
		return model.AssistCycle{}, err
	}
	defer release()
	current, err := s.c.Runs.LookupRun(ctx, nil, h.RunID)
	if err != nil {
		return model.AssistCycle{}, err
	}
	intent := holdCycleIntent(current, h, "resume")
	intent.Note = stateport.AssistNote(note)
	if h.OriginalExit > 0 && h.OriginalExit <= 255 {
		intent.FailedExit = new(h.OriginalExit)
	}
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
