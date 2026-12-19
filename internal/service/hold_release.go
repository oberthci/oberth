package service

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) acknowledgeHoldRelease(ctx context.Context, q holdRequest, lease holdLease) error {
	release, err := s.acquire(ctx, "hold:"+lease.run.ID)
	if err != nil {
		return err
	}
	defer release()
	intent := holdCycleIntent(lease.run, lease.hold, "abandon_ack")
	intent.Category = q.category
	intent.Participant = s.holdParticipant(ctx, q.actor.Identity)
	event, err := s.holdEndEvent(ctx, lease.run, intent, model.HoldEnd{Outcome: stepmodel.HoldReleased, Category: q.category, Reason: q.reason})
	if err != nil {
		return err
	}
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: q.actor.Identity, Reason: q.reason, Events: []stateport.EventWrite{event}}, intent)
}

func (s *Service) selectedActionHold(ctx context.Context, r stateport.Run, q holdRequest) (model.LiveHold, error) {
	if q.kind != "abandon" {
		return s.selectedHold(ctx, r, q.step)
	}
	rows, err := s.liveHolds(ctx, r)
	if err != nil {
		return model.LiveHold{}, err
	}
	return s.selectHold(ctx, r, rows, q.step)
}
