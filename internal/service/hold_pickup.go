package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) agentHoldReader(ctx context.Context, a actor.Actor, r stateport.Run) (bool, error) {
	if !r.Origin.AssistRequested || terminal(r.Status) {
		return false, nil
	}
	request, err := s.prepareHold(ctx, apicontract.Caller{Actor: a}, r.ID, "run_hold_exec")
	// Reading does not require control authority; pickup is optional for readers
	// who cannot inspect this hold. Explicit control calls keep their refusal.
	if err != nil && publicerr.Classify(err).Code() == publicerr.Forbidden {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	policy, err := s.c.Authority.KeyPolicy(ctx, request.actor)
	return policy.Agent, err
}

func (s *Service) pickUpHolds(ctx context.Context, a actor.Actor, r stateport.Run, holds []model.LiveHold) error {
	if len(holds) == 0 {
		return nil
	}
	agent, err := s.agentHoldReader(ctx, a, r)
	if err != nil || !agent {
		return err
	}
	if err := s.recordHoldPickups(ctx, a, r, holds); err != nil {
		return err
	}
	return s.pickupReadHolds(ctx, a, r, holds)
}

func (s *Service) pickUpLogHolds(ctx context.Context, a actor.Actor, r stateport.Run, q logcontract.Selector) error {
	if q.NodeID == "" && !q.StepSet || !r.Origin.AssistRequested || terminal(r.Status) {
		return nil
	}
	holds, err := s.liveHolds(ctx, r)
	if err != nil {
		return err
	}
	selected := selectedLogHolds(r, holds, q)
	if len(selected) == 0 {
		return nil
	}
	return s.pickUpHolds(ctx, a, r, selected)
}

func selectedLogHolds(r stateport.Run, holds []model.LiveHold, q logcontract.Selector) []model.LiveHold {
	var selected []model.LiveHold
	for _, h := range holds {
		if (q.NodeID == h.NodeID || q.NodeID == "" && q.StepSet && q.Step == h.Step) && pickupHoldBinding(r, h) {
			selected = append(selected, h)
		}
	}
	return selected
}

func (s *Service) pickupReadHolds(ctx context.Context, a actor.Actor, r stateport.Run, selected []model.LiveHold) error {
	request, err := s.prepareHold(ctx, apicontract.Caller{Actor: a}, r.ID, "run_hold_exec")
	if err != nil && publicerr.Classify(err).Code() == publicerr.Forbidden {
		return nil
	}
	if err != nil {
		return err
	}
	for _, h := range selected {
		if !pickupHoldBinding(r, h) {
			continue
		}
		if err := s.c.Holds.Pickup(ctx, request.run, h); err != nil {
			return err
		}
	}
	return nil
}

// The native read supplies the generation. Existing cycles need no write gate.
func (s *Service) recordHoldPickups(ctx context.Context, a actor.Actor, r stateport.Run, holds []model.LiveHold) error {
	for _, h := range holds {
		if !pickupHoldBinding(r, h) {
			continue
		}
		intent := holdCycleIntent(r, h, "pickup")
		if _, err := s.c.HoldStore.AssistCycle(ctx, intent); err == nil {
			continue
		} else if !isMissing(err) {
			return err
		}
		if err := s.recordHoldPickup(ctx, a, r, h); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) recordHoldPickup(ctx context.Context, a actor.Actor, r stateport.Run, h model.LiveHold) error {
	release, err := s.acquire(ctx, "hold:"+r.ID)
	if err != nil {
		return err
	}
	defer release()
	intent := holdCycleIntent(r, h, "pickup")
	if _, err := s.c.HoldStore.AssistCycle(ctx, intent); err == nil {
		return nil
	} else if !isMissing(err) {
		return err
	}
	if err := s.ReconcileHold(ctx, h); err != nil {
		return err
	}
	request, err := s.prepareHold(ctx, apicontract.Caller{Actor: a}, r.ID, "run_hold_exec")
	if err != nil {
		return err
	}
	current := request.run
	if terminal(current.Status) || current.Origin.NativeUID() != r.Origin.NativeUID() {
		return nil
	}
	intent.Revision = current.Revision
	event := s.event(current, model.EventRunUpdated, reasonAssisted, "pickup:"+heldIdentity(h.HeldNotice))
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: request.actor.Identity, Events: []stateport.EventWrite{event}}, intent)
}

func (s *Service) pickupError(err error) {
	if err != nil {
		s.c.OnError(err)
	}
}

func pickupHoldBinding(r stateport.Run, h model.LiveHold) bool {
	return h.State == "held" && !h.AvailabilityUnknown && selectedHoldBinding(r, h)
}
