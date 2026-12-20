package service

import (
	"context"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) PrepareRunHoldStats(ctx context.Context, c apicontract.Caller, q apicontract.RunHoldStatsArgs) (apicontract.Call[apicontract.RunHoldStats], error) {
	if q.View != "" && q.View != "summary" && q.View != "full" {
		return nil, bad("view")
	}
	if _, err := holdStatsWindow(s.c.Now().UTC(), q); err != nil {
		return nil, err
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
			if q.View != "full" {
				// Rows that grow with every repository, run, agent or release stay in the full view.
				stats.Repositories, stats.RepairedRuns, stats.Definitions, stats.Totals.Agents = nil, nil, nil, nil
				stats.Totals.ReleaseReasons = summaryReleaseReasons(stats.Totals.ReleaseReasons)
			}
			return apicontract.RunHoldStats{AssistStats: stats}, err
		})
	}), nil
}

// summaryReleaseReasons sums the free-text "other: ..." release reasons, one row
// per distinct text in the full view, into the "other" row they sort beside.
func summaryReleaseReasons(rows []model.AssistReasonCount) []model.AssistReasonCount {
	out := []model.AssistReasonCount{}
	for _, r := range rows {
		if r.Reason == "other" || strings.HasPrefix(r.Reason, "other: ") {
			if n := len(out); n > 0 && out[n-1].Reason == "other" {
				out[n-1].Count += r.Count
				continue
			}
			r.Reason = "other"
		}
		out = append(out, r)
	}
	return out
}

func (s *Service) holdStatsFilter(ctx context.Context, a actor.Actor, q apicontract.RunHoldStatsArgs, now time.Time) (stateport.AssistStatsFilter, error) {
	f, err := holdStatsWindow(now, q)
	if err != nil {
		return f, err
	}
	if q.Run != "" || q.ID != "" {
		if q.Run != "" {
			f.Until = now
		}
		return s.holdStatsRun(ctx, a, q, f)
	}
	f.Repositories, err = s.listRepositories(ctx, a, runQuery{Repo: q.Repo})
	return f, err
}

func holdStatsWindow(now time.Time, q apicontract.RunHoldStatsArgs) (stateport.AssistStatsFilter, error) {
	if q.Run != "" && q.ID != "" {
		return stateport.AssistStatsFilter{}, bad("run")
	}
	if q.Run != "" && q.Until != "" {
		return stateport.AssistStatsFilter{}, bad("until")
	}
	if q.Run != "" {
		q.Since = ""
	}
	if from, to, ok := strings.Cut(q.Since, "/"); ok {
		return holdStatsSpan(q, from, to)
	}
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

func holdStatsSpan(q apicontract.RunHoldStatsArgs, from, to string) (stateport.AssistStatsFilter, error) {
	start, startErr := runTimeBound(from, "since")
	end, endErr := runTimeBound(to, "since")
	if startErr != nil || endErr != nil || start.IsZero() || !end.After(start) {
		return stateport.AssistStatsFilter{}, bad("since")
	}
	if q.Until != "" {
		return stateport.AssistStatsFilter{}, bad("until")
	}
	return stateport.AssistStatsFilter{Since: start, Until: end, ExcludePlanted: q.ExcludePlanted}, nil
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
	selector := q.ID
	if q.Run != "" {
		selector = q.Run
	}
	r, err := s.resolveRun(ctx, a, runQuery{ID: selector, Repo: q.Repo, View: q.Run == ""})
	if err != nil {
		return f, err
	}
	f.RunID, f.Repositories = r.ID, []string{r.Repo}
	if q.Run != "" {
		f.OnlyRun = true
	}
	if q.Run != "" || q.Since == "" {
		f.Since = r.CreatedAt
		if r.StartedAt != nil {
			f.Since = *r.StartedAt
		}
	}
	if !f.Until.After(f.Since) {
		if q.Until != "" {
			return f, bad("until")
		}
		f.Until = f.Since.Add(time.Nanosecond)
	}
	return f, nil
}
