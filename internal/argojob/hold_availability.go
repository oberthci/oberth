package argojob

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func holdAvailability(h *model.LiveHold, err error) {
	err = holdReadiness(err)
	h.Actionable = err == nil
	h.Reason, h.Detail, h.Remedy = "", "", ""
	if err != nil {
		p := publicerr.Classify(holdActionError(err))
		h.Reason, h.Detail, h.Remedy = holdListingReason(err), p.Detail, p.Remedy()
		if h.AvailabilityUnknown {
			h.Reason = "availability unknown"
		}
	}
}

// Running siblings do not prevent an explicit held-cell action.
func holdReadiness(err error) error {
	if holdWaiting(err) {
		return nil
	}
	return err
}

func (e *Executor) observeHoldAvailability(ctx context.Context, t *tracking, h *model.LiveHold) bool {
	offers := &t.rerunOffers
	if e.config.PatchStore == nil {
		offers = nil // resumeFromStep refuses every step without a checkpoint store.
	}
	h.RerunFrom = nil
	w, err := e.checkHoldEligibility(ctx, holdEligibilityRequest{binding: t.binding, hold: h, observed: true, offers: offers, secretPush: offerSecretStep})
	// An unavailable read neither confirms a refusal nor spends the opening.
	h.AvailabilityUnknown = err != nil && !holdRefusal(err)
	holdAvailability(h, err)
	key := h.NodeID + "/" + h.PodUID + "/" + strconv.FormatInt(h.Generation, 10)
	if t.holdReasons == nil {
		t.holdReasons = map[string]string{}
	}
	offerErr := e.offerObservedHold(ctx, h)
	if previous, seen := t.holdReasons[key]; !seen || previous != h.Reason {
		attrs := []any{"run", h.RunID, "workflow", t.binding.Workflow.Name, "node", h.NodeID, "pod", h.PodName, "generation", h.Generation, "step", h.Step, "reason", h.Reason, "detail", h.Detail, "remedy", h.Remedy}
		if offerErr != nil {
			attrs = append(attrs, "offer_error", offerErr)
		}
		e.config.Logger.Info("hold availability", attrs...)
		t.holdReasons[key] = h.Reason
	}
	var recovery *holdRecoveryError
	paused := errors.As(err, &recovery) && recovery.recovery == holdRetry
	// Listing is read-only. An unavailable read leaves the helper clock alone.
	if !h.AvailabilityUnknown && paused != h.TTLPaused {
		e.setHoldWait(ctx, h, paused)
	}
	// A Workflow is returned only after attempt, policy and deadline checks.
	return w != nil && paused
}

// A refused offer, such as from the helper of a Pod made by the previous
// release, leaves the hold as observed: its own clock still bounds it.
func (e *Executor) offerObservedHold(ctx context.Context, h *model.LiveHold) error {
	if !h.AvailabilityUnknown && h.OfferedAt.IsZero() {
		return e.setHoldClock(ctx, h, "offer")
	}
	return nil
}

func (e *Executor) setHoldWait(ctx context.Context, h *model.LiveHold, paused bool) {
	op := "unpause"
	if paused {
		op = "pause"
	}
	if err := e.setHoldClock(ctx, h, op); err != nil {
		e.config.Logger.Warn("hold clock update failed", "run", h.RunID, "node", h.NodeID, "pod", h.PodName, "error", err)
	}
}

func (e *Executor) setHoldClock(ctx context.Context, h *model.LiveHold, op string) error {
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	command := holdOperation(*h, op, "readiness")
	output := &boundedOutput{limit: 4096}
	waitErr := e.execHold(ctx, ExecRequest{Pod: h.PodName, Container: "main", Command: command, Out: &boundedOutput{limit: 4096}, Err: output})
	if waitErr != nil {
		return waitErr
	}
	frame, _, ok := holdReply(output.body.Bytes())
	if !ok || frame.Type != "held" || frame.Generation != h.Generation || frame.OperationID != "readiness" || op == "offer" && frame.OfferedAt.IsZero() {
		return fmt.Errorf("invalid hold %s reply", op)
	}
	if op == "offer" {
		h.OfferedAt = frame.OfferedAt
	}
	applyHoldClock(h, frame)
	return nil
}

// Only a known native deadline may shorten the helper's current budget.
// A pickup can legitimately replace an older notice window with the full TTL.
func applyHoldClock(h *model.LiveHold, frame holdFrame) {
	if h.ClockReason == "native deadline" && h.RemainingMS < frame.RemainingMS {
		h.TTLPaused = frame.TTLPaused
		return
	}
	h.OpenBy = frame.OpenBy
	h.RemainingMS, h.OpenedMS, h.TTLPaused, h.ClockReason = frame.RemainingMS, frame.OpenedMS, frame.TTLPaused, frame.ClockReason
}
