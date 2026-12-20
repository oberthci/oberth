package service

import (
	"context"
	"errors"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) PrepareRunPatch(ctx context.Context, c apicontract.Caller, q apicontract.RunPatchArgs) (apicontract.Call[apicontract.RunPatch], error) {
	a, err := s.allow(ctx, c.Actor, "run_hold_exec")
	if err != nil {
		return nil, err
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: q.ID})
	if err != nil {
		return nil, err
	}
	if err = holdToolPolicy(a, r); err != nil {
		return nil, err
	}
	return func(ctx context.Context) (apicontract.RunPatch, error) {
		return authorizedRead(ctx, s, readAuthority{a, "run_hold_exec"}, func(ctx context.Context, a actor.Actor) (apicontract.RunPatch, error) {
			r, err := s.resolveRun(ctx, a, runQuery{ID: q.ID})
			if err != nil {
				return apicontract.RunPatch{}, err
			}
			if err = holdToolPolicy(a, r); err != nil {
				return apicontract.RunPatch{}, err
			}
			patch, err := s.c.Holds.Patch(ctx, r, q)
			if c.AgentLease.ID != "" {
				patch.RunID = r.ID
			}
			var refusal *stateport.HoldRefusalError
			if errors.As(err, &refusal) {
				err = s.recordHoldRefusal(holdCallerContext(ctx, c), stateport.Action{Actor: a.Identity}, holdRefusal(r, refusal.Hold), err)
			}
			if err == nil {
				patch.OtherOpenHolds = s.otherOpenHolds(ctx, r, model.HeldNotice{Step: q.Step})
			}
			return patch, err
		})
	}, nil
}
