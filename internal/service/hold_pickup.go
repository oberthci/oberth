package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// A held log read opens the hold only for the agent that pushed the run, ":push"
// identities included. Any other identity's read is a look: it opens a hold only
// by an explicit claim, exec, patch or resume.
func (s *Service) agentHoldReader(ctx context.Context, a actor.Actor, r stateport.Run) (bool, error) {
	if r.Origin.Actor == "" || a.Identity != r.Origin.Actor || !r.Origin.AssistRequested || terminal(r.Status) {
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
	if request.actor.Identity != request.run.Origin.Actor || strings.HasPrefix(request.actor.Fingerprint, "bearer:") {
		return false, nil
	}
	policy, err := s.c.Authority.KeyPolicy(ctx, request.actor)
	return policy.Agent, err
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
	selected := selectedLogHolds(r, holds, q)
	if len(selected) == 0 {
		return nil
	}
	if err := s.recordLogLooks(ctx, a, r, selected); err != nil {
		return err
	}
	if err := s.recordHoldPickups(ctx, a, r, selected); err != nil {
		return err
	}
	return s.pickupReadHolds(ctx, a, r, selected)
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

// The native read supplies the generation. Attributed or closed cycles need no write gate.
func (s *Service) recordHoldPickups(ctx context.Context, a actor.Actor, r stateport.Run, holds []model.LiveHold) error {
	for _, h := range holds {
		if !pickupHoldBinding(r, h) {
			continue
		}
		intent := holdCycleIntent(r, h, "pickup")
		cycle, err := s.c.HoldStore.AssistCycle(ctx, intent)
		if err == nil && !stateport.NeedsAssistPickup(cycle) {
			continue
		}
		if err != nil && !isMissing(err) {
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
	cycle, err := s.c.HoldStore.AssistCycle(ctx, intent)
	if err == nil && !stateport.NeedsAssistPickup(cycle) {
		return nil
	}
	if err != nil && !isMissing(err) {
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
	intent.Participant = s.holdParticipant(ctx, request.actor.Identity)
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

func (s *Service) recordLogLooks(ctx context.Context, a actor.Actor, r stateport.Run, holds []model.LiveHold) error {
	request, err := s.prepareHold(ctx, apicontract.Caller{Actor: a}, r.ID, "run_hold_exec")
	if err != nil {
		return err
	}
	for _, h := range holds {
		q := holdCycleIntent(request.run, h, "looked")
		q.Participant = s.holdParticipant(ctx, request.actor.Identity)
		people, err := s.c.HoldStore.HoldParticipants(ctx, q)
		if err != nil {
			return err
		}
		recorded := false
		for _, p := range people {
			if stateport.SameHoldParticipantReceipt(p, *q.Participant) {
				_, recorded = p.Actions["looked"]
			}
		}
		if !recorded {
			if err := s.c.HoldStore.TellHold(ctx, stateport.Action{Actor: request.actor.Identity}, q); err != nil {
				return err
			}
		}
	}
	return nil
}
