package service

import (
	"context"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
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
			return patch, err
		})
	}, nil
}
