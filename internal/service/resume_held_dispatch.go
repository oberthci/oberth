package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Reserve an operation ID for receipts and patch capture without an intervention.
// Claim the operator only after native preflight, immediately before rerun exec.
type heldResumeAttempt struct {
	service    *Service
	actor      string
	caller     actor.Actor
	intent     stateport.HoldAction
	sequence   int64
	fixSHA     string
	dispatched bool
}

func (a *heldResumeAttempt) reserve(ctx context.Context) (string, error) {
	cycle, err := a.service.acceptHeldCycle(ctx, a.actor, a.intent)
	if err != nil {
		return "", err
	}
	if cycle.FixSHA != "" && cycle.FixSHA != a.fixSHA {
		return "", heldResumeRefusal("hold already has a commit dispatch", model.HoldRetryRemedy)
	}
	a.sequence = cycle.Sequence
	a.dispatched = cycle.FixSHA != ""
	return fmt.Sprintf("cycle-%d", cycle.Sequence), nil
}

func (a *heldResumeAttempt) dispatch(ctx context.Context) error {
	lease, err := a.service.prepareHold(ctx, apicontract.Caller{Actor: a.caller}, a.intent.RunID, "run_resume")
	if err != nil {
		return err
	}
	if a.intent.Cycle.FixSHA != "" {
		if err = a.service.resumeBranchPolicy(ctx, lease.run); err != nil {
			return err
		}
		if _, err = a.service.heldCommitHead(ctx, lease.actor, lease.run, a.intent.Cycle.FixSHA); err != nil {
			return err
		}
	}
	a.intent.Cycle.Operation = "resume"
	a.intent.Participant = a.service.holdParticipant(ctx, a.actor)
	_, err = a.service.acceptHeldCycle(ctx, a.actor, a.intent)
	a.dispatched = err == nil
	return err
}

func (a *heldResumeAttempt) result(ctx context.Context, lease holdLease, err error) error {
	if err == nil && a.sequence > 0 {
		return a.service.recordResumedEnd(ctx, lease.run, a.intent, a.actor)
	}
	if err == nil || a.sequence == 0 {
		return err
	}
	if !a.dispatched || inspectionRefused(err) {
		return errors.Join(err, a.service.refuseHeldResume(ctx, a.actor, lease, err))
	}
	return errors.Join(err, a.checkpointUnconfirmed(ctx, lease))
}

func (a *heldResumeAttempt) checkpointUnconfirmed(ctx context.Context, lease holdLease) error {
	s, r, h := a.service, lease.run, lease.hold
	release, err := s.acquire(ctx, "hold:"+r.ID)
	if err != nil {
		return err
	}
	defer release()
	if _, ended, err := s.holdEndRecord(ctx, r, h.HeldNotice); err != nil || ended {
		return err
	}
	return s.checkpointHold(ctx, a.actor, lease, stateport.AssistCycleChange{Cause: "dispatch_unknown"})
}

func (s *Service) refuseHeldResume(ctx context.Context, actor string, lease holdLease, cause error) error {
	reason := holdRefusalReason(cause)
	if errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return nil
	}
	if reason == "" {
		// Internal failures still count, without retaining private error text.
		reason = "resume unavailable"
	}
	current, err := s.c.Runs.LookupRun(ctx, nil, lease.run.ID)
	if err != nil {
		return err
	}
	q := holdCycleIntent(current, lease.hold, "resume_refused")
	q.RefusalReason = reason
	q.Participant = s.holdParticipant(ctx, actor)
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: actor, Reason: "refused after accept, no dispatch: " + q.RefusalReason}, q)
}
