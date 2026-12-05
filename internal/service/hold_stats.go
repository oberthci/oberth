package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) PrepareRunHoldStats(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldStatsArgs) (apicontract.Call[apicontract.RunHoldStats], error) {
	durations := map[string]time.Duration{"": 24 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}
	duration, ok := durations[q.Since]
	if !ok {
		return nil, bad("since")
	}
	a, err := s.allow(ctx, c.Actor, "run_hold_stats")
	if err != nil {
		return nil, err
	}
	if _, err = s.listRepositories(ctx, a, runQuery{Repo: q.Repo}); err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.RunHoldStats, error) {
		return authorizedRead(ctx, s, readAuthority{a, "run_hold_stats"}, func(ctx context.Context, current actor.Actor) (apicontract.RunHoldStats, error) {
			repos, err := s.listRepositories(ctx, current, runQuery{Repo: q.Repo})
			if err != nil {
				return apicontract.RunHoldStats{}, err
			}
			until := s.c.Now().UTC()
			stats, err := s.c.HoldStore.AssistStats(ctx, stateport.AssistStatsFilter{Repositories: repos, Since: until.Add(-duration), Until: until})
			return apicontract.RunHoldStats{AssistStats: stats}, err
		})
	}), nil
}
