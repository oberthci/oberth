package service

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) acknowledgeHoldRelease(ctx context.Context, q holdRequest, lease holdLease) error {
	release, err := s.acquire(ctx, "hold:"+lease.run.ID)
	if err != nil {
		return err
	}
	defer release()
	r, err := s.c.Runs.Run(ctx, lease.run.ID)
	if err != nil {
		return err
	}
	return s.c.HoldStore.Assist(ctx, stateport.Action{Actor: q.actor.Identity}, holdCycleIntent(r, lease.hold, "abandon_ack"))
}
