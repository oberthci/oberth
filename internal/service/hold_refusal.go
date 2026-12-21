package service

import (
	"context"
	"errors"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Preserve the deliberately public reason, never private native error prose.
func holdRefusalReason(err error) string {
	e := publicerr.Classify(err)
	switch e.Code() {
	case publicerr.InvalidInput, publicerr.Ambiguous, publicerr.InvalidTransition, publicerr.NotFound, publicerr.Conflict:
		if stateport.ValidHoldRefusalReason(e.Reason()) {
			return e.Reason()
		}
	}
	return ""
}

func inspectionRefused(err error) bool {
	return err != nil && model.HoldGitInspectionError(publicerr.Classify(err).ID) != nil
}

func (s *Service) recordHoldRefusal(ctx context.Context, a stateport.Action, q stateport.HoldRefusal, cause error) error {
	if cause == nil || ctx.Err() != nil {
		return cause
	}
	q.Reason = holdRefusalReason(cause)
	if q.Reason == "" && q.Resume && (errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded)) {
		q.Reason = "resume unavailable"
	}
	if q.Reason == "" {
		return cause
	}
	q.PatchOnly = q.PatchOnly || q.Reason == "patch-only hold: exec disabled"
	q.Participant = s.holdParticipant(ctx, a.Actor)
	err := s.c.HoldStore.RefuseHold(ctx, a, q)
	return errors.Join(cause, err)
}

func holdRefusal(r stateport.Run, h model.LiveHold) stateport.HoldRefusal {
	return stateport.HoldRefusal{PatchOnly: h.PatchOnly, RunID: r.ID, Step: h.Step, NodeID: h.NodeID, PodUID: h.PodUID, Generation: h.Generation, NativeUID: r.Origin.NativeUID()}
}

func (s *Service) recordReportedRefusal(ctx context.Context, r stateport.Run, h model.LiveHold) error {
	if !heldStepBinding(r.ID, h) || h.Actionable || h.Reason == "" || h.ResumePending() || !stateport.ValidHoldRefusalReason(h.Reason) {
		return nil
	}
	switch h.Reason {
	case model.HoldReleasePendingReason, model.HoldReleasedReason, model.HoldClosedReason:
		return nil
	}
	q := holdRefusal(r, h)
	q.Reason, q.Reported = h.Reason, true
	return s.c.HoldStore.RefuseHold(ctx, stateport.Action{Actor: "native"}, q)
}
