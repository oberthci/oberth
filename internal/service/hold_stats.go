package service

import (
	"context"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) PrepareRunHoldStats(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldStatsArgs) (apicontract.Call[apicontract.RunHoldStats], error) {
	if q.Run == "" {
		if _, _, err := holdStatsWindow(q.Since, s.c.Now()); err != nil {
			return nil, err
		}
	}
	a, err := s.allow(ctx, c.Actor, "run_hold_stats")
	if err != nil {
		return nil, err
	}
	if _, err = s.holdStatsFilter(ctx, a, q, s.c.Now().UTC()); err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (apicontract.RunHoldStats, error) {
		return authorizedRead(ctx, s, readAuthority{a, "run_hold_stats"}, func(ctx context.Context, current actor.Actor) (apicontract.RunHoldStats, error) {
			now := s.c.Now().UTC()
			filter, err := s.holdStatsFilter(ctx, current, q, now)
			if err != nil {
				return apicontract.RunHoldStats{}, err
			}
			stats, err := s.c.HoldStore.AssistStats(ctx, filter)
			if !filter.Until.Equal(now) {
				// Current leases cannot describe claims at a past or future endpoint.
				stats.Claims = nil
			}
			return apicontract.RunHoldStats{AssistStats: stats}, err
		})
	}), nil
}

// holdStatsFilter selects the visible runs of the window, or the one run from
// its start (creation if never started) to now.
func (s *Service) holdStatsFilter(ctx context.Context, a actor.Actor, q apicontract.RunHoldStatsArgs, now time.Time) (stateport.AssistStatsFilter, error) {
	if q.Run != "" {
		r, err := s.resolveRun(ctx, a, runQuery{ID: q.Run, Repo: q.Repo})
		if err != nil {
			return stateport.AssistStatsFilter{}, err
		}
		at := r.CreatedAt
		if r.StartedAt != nil {
			at = *r.StartedAt
		}
		until := now
		if !until.After(at) {
			until = at.Add(time.Nanosecond)
		}
		return stateport.AssistStatsFilter{Repositories: []string{r.Repo}, RunID: r.ID, Since: at.UTC(), Until: until.UTC()}, nil
	}
	repos, err := s.listRepositories(ctx, a, runQuery{Repo: q.Repo})
	if err != nil {
		return stateport.AssistStatsFilter{}, err
	}
	since, until, err := holdStatsWindow(q.Since, now)
	return stateport.AssistStatsFilter{Repositories: repos, Since: since, Until: until}, err
}

// holdStatsWindow reads a rolling window ending now, or an RFC3339 start with
// an optional RFC3339 end ("from/to"); an open range ends now.
func holdStatsWindow(since string, now time.Time) (time.Time, time.Time, error) {
	durations := map[string]time.Duration{"": 24 * time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour, "30d": 30 * 24 * time.Hour}
	if duration, ok := durations[since]; ok {
		return now.Add(-duration), now, nil
	}
	from, to, ranged := strings.Cut(since, "/")
	start, err := time.Parse(time.RFC3339Nano, from)
	end := now
	if err == nil && ranged {
		end, err = time.Parse(time.RFC3339Nano, to)
	}
	if err != nil || !end.After(start) {
		return time.Time{}, time.Time{}, bad("since")
	}
	return start.UTC(), end.UTC(), nil
}
