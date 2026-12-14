package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func runTimeBound(raw, field string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, bad(field)
	}
	at = at.UTC()
	if at.Year() < 0 || at.Year() > 9999 {
		return time.Time{}, bad(field)
	}
	return at, nil
}
func runCountFilter(scope []string, q apicontract.UpstreamViewArgs) (stateport.RunFilter, error) {
	since, err := runTimeBound(q.Since, "since")
	if err != nil {
		return stateport.RunFilter{}, err
	}
	until, err := runTimeBound(q.Until, "until")
	if err != nil {
		return stateport.RunFilter{}, err
	}
	if q.Since != "" && q.Until != "" && until.Before(since) {
		return stateport.RunFilter{}, bad("until")
	}
	filter := stateport.RunFilter{CurrentRefs: q.Latest, Repositories: scope, Ref: q.Ref, Query: q.Query, Since: since, Limit: stateport.RunPageLimit}
	if q.Until != "" {
		filter.Until = &until
	}
	return filter, nil
}

func (s *Service) groupedRunCounts(ctx context.Context, f stateport.RunFilter, q apicontract.UpstreamViewArgs) (apicontract.RunCounts, error) {
	total := 0
	byRepo := map[string]map[stepmodel.RunStatus]int{}
	totals := map[stepmodel.RunStatus]int{}
	add := func(repo string, status stepmodel.RunStatus, n int) {
		total += n
		if byRepo[repo] == nil {
			byRepo[repo] = map[stepmodel.RunStatus]int{}
		}
		byRepo[repo][status] += n
		totals[status] += n
	}
	var groups []stateport.RunCountGroup
	var err error
	if q.Held {
		groups, err = s.liveHeldCountGroups(ctx, f)
	} else {
		groups, err = s.c.Runs.RunCountGroups(ctx, f)
	}
	if err != nil {
		return apicontract.RunCounts{}, err
	}
	for _, g := range groups {
		add(g.Repo, g.Status, g.Count)
	}
	out := runCountValues(totals)
	out.ServerTime = s.c.Now()
	out.Total = &total
	if q.Held {
		out.Held = &total
	}
	if q.ByRepo {
		repos := []apicontract.RunRepositoryCounts{}
		for repo, counts := range byRepo {
			repos = append(repos, apicontract.RunRepositoryCounts{Repo: repo, Counts: counts})
		}
		slices.SortFunc(repos, func(a, b apicontract.RunRepositoryCounts) int { return strings.Compare(a.Repo, b.Repo) })
		out.Repositories = &repos
	}
	return out, nil
}

func runCountValues(counts map[stepmodel.RunStatus]int) apicontract.RunCounts {
	return apicontract.RunCounts{Queued: counts[stepmodel.RunQueued], Running: counts[stepmodel.RunRunning], Passed: counts[stepmodel.RunPassed], Failed: counts[stepmodel.RunFailed], Cancelled: counts[stepmodel.RunCancelled]}
}

// runViewCounts keeps the list's four count scopes in one response.
func (s *Service) runViewCounts(ctx context.Context, f stateport.RunFilter, q apicontract.UpstreamViewArgs) (apicontract.RunCounts, error) {
	out, err := s.groupedRunCounts(ctx, f, q)
	if err != nil || !q.ByRepo || q.Latest || q.Held || q.Since != "" || q.Until != "" {
		return out, err
	}
	views := map[string][]apicontract.RunRepositoryCounts{}
	out.Views = &views
	for _, key := range []string{"passed", "failed", "held"} {
		scope, args := f, q
		if key == "held" {
			args.Held = true
		} else {
			scope.Since = out.ServerTime.Add(-24 * time.Hour)
			scope.Status = stepmodel.RunStatus(key)
		}
		if key == "failed" {
			scope.CurrentRefs = true
		}
		counts, readErr := s.groupedRunCounts(ctx, scope, args)
		if readErr != nil {
			return apicontract.RunCounts{}, readErr
		}
		views[key] = *counts.Repositories
	}
	return out, nil
}
