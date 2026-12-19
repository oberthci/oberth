package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) PrepareRunHoldStats(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldStatsArgs) (apicontract.Call[apicontract.RunHoldStats], error) {
	filter, err := holdStatsWindow(s.c.Now().UTC(), q)
	if err != nil {
		return nil, err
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
			filter := filter
			filter.Repositories = repos
			if q.ID != "" {
				filter, err = s.holdStatsRun(ctx, current, q, filter)
				if err != nil {
					return apicontract.RunHoldStats{}, err
				}
			}
			stats, err := s.c.HoldStore.AssistStats(ctx, filter)
			return apicontract.RunHoldStats{AssistStats: stats}, err
		})
	}), nil
}

func holdStatsWindow(now time.Time, q apicontract.RunHoldStatsArgs) (stateport.AssistStatsFilter, error) {
	until, err := runTimeBound(q.Until, "until")
	if err != nil {
		return stateport.AssistStatsFilter{}, err
	}
	if until.IsZero() {
		until = now
	}
	since, err := holdStatsSince(until, q.Since)
	if err != nil {
		return stateport.AssistStatsFilter{}, err
	}
	if !since.Before(until) {
		return stateport.AssistStatsFilter{}, bad("until")
	}
	return stateport.AssistStatsFilter{Since: since, Until: until, ExcludePlanted: q.ExcludePlanted}, nil
}

func holdStatsSince(until time.Time, value string) (time.Time, error) {
	switch value {
	case "", "24h":
		return until.Add(-24 * time.Hour), nil
	case "7d":
		return until.AddDate(0, 0, -7), nil
	case "30d":
		return until.AddDate(0, 0, -30), nil
	default:
		return runTimeBound(value, "since")
	}
}

func (s *Service) holdStatsRun(ctx context.Context, a actor.Actor, q apicontract.RunHoldStatsArgs, f stateport.AssistStatsFilter) (stateport.AssistStatsFilter, error) {
	r, err := s.resolveRun(ctx, a, runQuery{ID: q.ID, Repo: q.Repo, View: true})
	if err != nil {
		return f, err
	}
	f.RunID, f.Repositories = r.ID, []string{r.Repo}
	if q.Since == "" {
		f.Since = r.CreatedAt
		if r.StartedAt != nil {
			f.Since = *r.StartedAt
		}
		if q.Until == "" && !f.Until.After(f.Since) {
			f.Until = f.Since.Add(time.Nanosecond)
		}
	}
	return f, nil
}
