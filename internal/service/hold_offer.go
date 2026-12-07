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
	if h.State != "held" {
		q.Cycle.Outcome = "unknown"
		if h.State == "expired" {
			q.Cycle.Outcome = "expired"
		}
	}
	if cycle, err := s.c.HoldStore.AssistCycle(ctx, q); err == nil {
		if cycle.NativeUID == r.Origin.NativeUID() && q.Cycle.LeavesCycle(cycle) {
			return nil
		}
	} else if !isMissing(err) {
		return err
	}
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: "native"}, q)
}
