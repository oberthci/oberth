package service

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) acknowledgeHoldRelease(ctx context.Context, q holdRequest, lease holdLease) error {
	release, err := s.acquire(ctx, "hold:"+lease.run.ID)
	if err != nil {
		return err
	}
	defer release()
	intent := holdCycleIntent(lease.run, lease.hold, "abandon_ack")
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: q.actor.Identity}, intent)
}

func (s *Service) selectedActionHold(ctx context.Context, r stateport.Run, q holdRequest) (model.LiveHold, error) {
	if q.kind != "abandon" {
		return s.selectedHold(ctx, r, q.step)
	}
	rows, err := s.liveHolds(ctx, r)
	if err != nil {
		return model.LiveHold{}, err
	}
	if len(selectedHoldRows(rows, q.step)) == 0 {
		released, err := s.c.HoldStore.HoldReleased(ctx, r.ID, q.step, r.Origin.NativeUID())
		if err != nil {
			return model.LiveHold{}, err
		}
		if released {
			return model.LiveHold{}, stateport.CheckHoldRelease("released")
		}
	}
	return selectHold(r, rows, q.step)
}
