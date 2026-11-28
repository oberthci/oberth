package service

import (
	"context"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// PrepareRunNext reads the exact resumed result. Rerun admission stays independent.
func (s *Service) PrepareRunNext(ctx context.Context, c apicontract.Caller, q apicontract.RunNextArgs) (apicontract.Call[apicontract.RunDecision], error) {
	a, err := s.allow(ctx, c.Actor, "run_next")
	if err != nil {
		return nil, err
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: q.ID})
	if err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.RunDecision, error) {
		return authorizedRead(ctx, s, readAuthority{a, "run_next"}, func(ctx context.Context, current actor.Actor) (apicontract.RunDecision, error) {
			latest, err := s.resolveRun(ctx, current, runQuery{ID: r.ID})
			if err != nil {
				return apicontract.RunDecision{}, err
			}
			if latest.Status != stepmodel.RunPassed || latest.Origin.ResumedFrom == "" || latest.CommitSHA == nil {
				return apicontract.RunDecision{}, bad("passed resumed run")
			}
			return apicontract.RunDecision{RunID: latest.ID, FixSHA: *latest.CommitSHA, ResumedFrom: latest.Origin.ResumedFrom, Revision: latest.Revision}, nil
		})
	}), nil
}
