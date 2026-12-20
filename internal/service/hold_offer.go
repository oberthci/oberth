package service

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// ObserveHold records an offer independently of agent pickup or intervention.
// A terminal helper receipt can be the first observation after server recovery.
func (s *Service) ObserveHold(ctx context.Context, h model.LiveHold) error {
	release, err := s.acquire(ctx, "hold:"+h.RunID)
	if err != nil {
		return err
	}
	defer release()
	if h.LossCause != "" {
		if err := s.reconcileReceipt(ctx, h); err != nil {
			return err
		}
		if err := s.c.HoldStore.RecordHoldLoss(ctx, h); err != nil {
			return err
		}
		// A hold that had ended before, or was never offered, records no loss.
		// Its receipt still closes a resumed cycle and proves the offer below.
	}
	if err := s.ReconcileHold(ctx, h); err != nil {
		return err
	}
	// Arming or a missing Pod alone cannot prove that a hold was offered.
	if h.AvailabilityUnknown || h.Generation < 1 || h.PodUID == "" || h.State == "rerunning" {
		return nil
	}
	return s.recordHoldOffer(ctx, h)
}

func (s *Service) recordHoldOffer(ctx context.Context, h model.LiveHold) error {
	r, err := s.c.Runs.LookupRun(ctx, nil, h.RunID)
	if err != nil {
		return err
	}
	q := holdCycleIntent(r, h, "offer")
	q.Kind = "offer"
	q.HeldSince, q.TTLSeconds = h.HeldSince, h.SecondsAfterOpen
	if h.State != "held" {
		q.Cycle.Outcome = "unknown"
		if h.State == "expired" {
			q.Cycle.Outcome = "expired"
			q.Cycle.Cause = h.ClockReason
		}
	}
	if err := s.c.HoldStore.Assist(ctx, stateport.Action{}, q); err != nil {
		return err
	}
	if h.State == "expired" {
		return s.expiredHoldEvent(ctx, r, h)
	}
	return s.recordReportedRefusal(ctx, r, h)
}
