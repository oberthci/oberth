package api_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
	"testing"
	"time"
)

func exampleRunScope(run apicontract.RunRecord, q apicontract.RunListArgs) bool {
	upstream, _, _ := strings.Cut(run.Repo, "/")
	return (len(q.Repo) == 0 || slices.Contains(q.Repo, run.Repo)) && (q.Ref == "" || q.Ref == run.Ref) &&
		(q.RefGlob == "" || stateport.MatchRefGlob(q.RefGlob, run.Ref)) &&
		(q.Status == "" || q.Status == string(run.Status)) && (q.Upstreams == nil || slices.Contains(q.Upstreams, upstream))
}
func exampleRunHeld(run apicontract.RunRecord) bool { return strings.HasPrefix(run.ID, "22222222") }
func exampleRunMatches(run apicontract.RunRecord, q apicontract.RunListArgs) bool {
	commit := ""
	if run.CommitSHA != nil {
		commit = *run.CommitSHA
	}
	if !exampleRunScope(run, q) || !strings.Contains(strings.ToLower(run.ID+" "+commit+" "+run.Repo+" "+run.Ref), strings.ToLower(q.Query)) {
		return false
	}
	if q.View == "running" && (!slices.Contains([]stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning}, run.Status) || exampleRunHeld(run)) {
		return false
	}
	if (q.Held || q.View == "held") && !exampleRunHeld(run) {
		return false
	}
	since, _ := time.Parse(time.RFC3339Nano, q.Since)
	return since.IsZero() || !run.CreatedAt.Before(since)
}
func exampleCountsExtended(q apicontract.UpstreamViewArgs) bool {
	return len(q.Repos) > 0 || q.ByRepo || q.Latest || q.Held || q.Since != "" || q.Until != "" || q.Repo != "" || q.Ref != "" || q.Query != ""
}
func exampleCountsFilter(q apicontract.UpstreamViewArgs, runs []apicontract.RunRecord) (apicontract.RunListArgs, []apicontract.RunRecord) {
	filter := apicontract.RunListArgs{Repo: q.Repos, Ref: q.Ref, Since: q.Since, Latest: q.Latest, Query: q.Query}
	if q.Repo != "" {
		filter.Repo = []string{q.Repo}
	}
	if q.Held {
		filter.View = "held"
	}
	if q.Upstreams != nil && *q.Upstreams != "*" {
		if *q.Upstreams == "" {
			return filter, nil
		}
		filter.Upstreams = strings.Split(*q.Upstreams, ",")
	}
	if q.Latest {
		runs = exampleLatestRuns(runs)
	}
	return filter, runs
}

func exampleCountMatches(run apicontract.RunRecord, filter apicontract.RunListArgs, until string) bool {
	end, _ := time.Parse(time.RFC3339Nano, until)
	return exampleRunMatches(run, filter) && (until == "" || run.CreatedAt.Before(end))
}

// Fixtures are in descending acceptance order, as returned by the real store.
func exampleLatestRuns(runs []apicontract.RunRecord) []apicontract.RunRecord {
	seen := map[[2]string]bool{}
	latest := []apicontract.RunRecord{}
	for _, run := range runs {
		key := [2]string{run.Repo, run.Ref}
		if !seen[key] {
			latest = append(latest, run)
			seen[key] = true
		}
	}
	return latest
}

func TestUIExampleRunSincePreservesTodayViews(t *testing.T) {
	now := testNow()
	rows := []apicontract.RunRecord{
		{RunSummary: stepmodel.RunSummary{ID: "new", Status: stepmodel.RunFailed, CreatedAt: now, FinishedAt: &now}},
		{RunSummary: stepmodel.RunSummary{ID: "old", Status: stepmodel.RunPassed, CreatedAt: now.Add(-24 * time.Hour), FinishedAt: &now}},
	}
	for _, tc := range []struct{ view, want string }{{"all", "new"}, {"failed-today", "new"}, {"passed-today", "old"}} {
		t.Run(tc.view, func(t *testing.T) {
			page := exampleRunPage(rows, apicontract.Caller{}, apicontract.RunListArgs{View: tc.view, Since: now.Add(-time.Hour).Format(time.RFC3339Nano), Limit: 1})
			if page.Total != 1 || len(page.Runs) != 1 || page.Runs[0].ID != tc.want {
				t.Fatal(tc.view, page)
			}
		})
	}
}
