package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) agentHoldReader(ctx context.Context, a actor.Actor, r stateport.Run) (bool, error) {
	if !r.Origin.AssistRequested || terminal(r.Status) || defaultHoldPolicy(a, r) != nil {
		return false, nil
	}
	policy, err := s.c.Authority.KeyPolicy(ctx, a)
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
	return s.recordHoldPickups(ctx, a, r, holds)
}

func (s *Service) pickUpLogHolds(ctx context.Context, a actor.Actor, r stateport.Run, q logcontract.Selector) error {
	if q.NodeID == "" && !q.StepSet {
		return nil
	}
	agent, err := s.agentHoldReader(ctx, a, r)
	if err != nil || !agent {
		return err
	}
	holds, err := s.liveHolds(ctx, r)
	if err != nil {
		return err
	}
	selected := []model.LiveHold{}
	for _, h := range holds {
		if q.NodeID == h.NodeID || q.NodeID == "" && q.StepSet && q.Step == h.Step {
			selected = append(selected, h)
		}
	}
	return s.recordHoldPickups(ctx, a, r, selected)
}

// The native read supplies the generation; the store records its first reader
// once. Repeated reads neither advance the audit head nor replace the actor.
func (s *Service) recordHoldPickups(ctx context.Context, a actor.Actor, r stateport.Run, holds []model.LiveHold) error {
	release, err := s.acquire(ctx, "hold:"+r.ID)
	if err != nil {
		return err
	}
	defer release()
	for _, h := range holds {
		if h.State != "held" || h.AvailabilityUnknown || !selectedHoldBinding(r, h) {
			continue
		}
		if err := s.ReconcileHold(ctx, h); err != nil {
			return err
		}
		current, err := s.c.Runs.Run(ctx, r.ID)
		if err != nil {
			return err
		}
		if terminal(current.Status) || current.Origin.NativeUID() != r.Origin.NativeUID() {
			continue
		}
		intent := holdCycleIntent(current, h, "pickup")
		event := s.event(current, model.EventRunUpdated, reasonAssisted, "pickup:"+heldIdentity(h.HeldNotice))
		if err := s.c.HoldStore.Assist(ctx, stateport.Action{Actor: a.Identity, Events: []stateport.EventWrite{event}}, intent); err != nil {
			return err
		}
	}
	return nil
}
