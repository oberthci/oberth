package api_test

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"time"
)

func exampleRunCounts(runs []apicontract.RunRecord) apicontract.HandlerFunc[apicontract.UpstreamViewArgs, apicontract.RunCounts] {
	return func(_ context.Context, _ apicontract.Caller, q apicontract.UpstreamViewArgs) (apicontract.Call[apicontract.RunCounts], error) {
		return func(context.Context) (apicontract.RunCounts, error) {
			out := exampleCounts(runs, q)
			if q.ByRepo && !q.Latest && !q.Held && q.Since == "" && q.Until == "" {
				views := map[string][]apicontract.RunRepositoryCounts{}
				out.Views = &views
				for _, key := range []string{"passed", "failed", "held"} {
					args := q
					if key == "held" {
						args.Held = true
					} else {
						args.Since = browserNow().Add(-24 * time.Hour).Format(time.RFC3339)
					}
					args.Latest = key == "failed"
					values := exampleCounts(runs, args)
					views[key] = *values.Repositories
				}
			}
			return out, nil
		}, nil
	}
}
func exampleCounts(runs []apicontract.RunRecord, q apicontract.UpstreamViewArgs) apicontract.RunCounts {
	if !exampleCountsExtended(q) && (q.Upstreams == nil || *q.Upstreams == "*") {
		return apicontract.RunCounts{Queued: 1, Running: 2, Passed: 140, Failed: 9, Cancelled: 3}
	}
	filter, runs := exampleCountsFilter(q, runs)
	counts := apicontract.RunCounts{}
	groups := map[string]map[stepmodel.RunStatus]int{}
	for _, run := range runs {
		if !exampleCountMatches(run, filter, q.Until) {
			continue
		}
		if groups[run.Repo] == nil {
			groups[run.Repo] = map[stepmodel.RunStatus]int{}
		}
		groups[run.Repo][run.Status]++
		exampleIncrementCount(&counts, run.Status)
	}
	if q.ByRepo {
		repos := []apicontract.RunRepositoryCounts{}
		for repo, values := range groups {
			repos = append(repos, apicontract.RunRepositoryCounts{Repo: repo, Counts: values})
		}
		counts.Repositories = &repos
	}
	total := counts.Queued + counts.Running + counts.Passed + counts.Failed + counts.Cancelled
	if q.Held {
		counts.Held = &total
	}
	if exampleCountsExtended(q) {
		counts.ServerTime = browserNow()
		counts.Total = &total
	}
	return counts
}
func exampleIncrementCount(counts *apicontract.RunCounts, status stepmodel.RunStatus) {
	switch status {
	case stepmodel.RunQueued:
		counts.Queued++
	case stepmodel.RunRunning:
		counts.Running++
	case stepmodel.RunPassed:
		counts.Passed++
	case stepmodel.RunFailed:
		counts.Failed++
	case stepmodel.RunCancelled:
		counts.Cancelled++
	}
}
