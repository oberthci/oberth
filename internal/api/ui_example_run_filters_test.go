package api_test

import (
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
	"strings"
	"time"
)

func exampleRunScope(run apicontract.RunRecord, q apicontract.RunListArgs) bool {
	upstream, _, _ := strings.Cut(run.Repo, "/")
	return (q.Repo == "" || q.Repo == run.Repo) && (len(q.Repos) == 0 || slices.Contains(q.Repos, run.Repo)) && (q.Ref == "" || q.Ref == run.Ref) && (q.Status == "" || q.Status == string(run.Status)) && (len(q.Upstreams) == 0 || slices.Contains(q.Upstreams, upstream))
}
func exampleRunHeld(run apicontract.RunRecord) bool { return strings.HasPrefix(run.ID, "22222222") }
func exampleRunMatches(run apicontract.RunRecord, q apicontract.RunListArgs) bool {
	if !exampleRunScope(run, q) {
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
	return len(q.Repos) > 0 || q.ByRepo || q.Held || q.Since != "" || q.Until != "" || q.Repo != "" || q.Ref != ""
}
func exampleCountsFilter(q apicontract.UpstreamViewArgs, runs []apicontract.RunRecord) (apicontract.RunListArgs, []apicontract.RunRecord) {
	filter := apicontract.RunListArgs{Repos: q.Repos, Repo: q.Repo, Ref: q.Ref, Since: q.Since}
	if q.Held {
		filter.View = "held"
	}
	if q.Upstreams != nil && *q.Upstreams != "*" {
		if *q.Upstreams == "" {
			return filter, nil
		}
		filter.Upstreams = strings.Split(*q.Upstreams, ",")
	}
	return filter, runs
}

func exampleCountMatches(run apicontract.RunRecord, filter apicontract.RunListArgs, until string) bool {
	end, _ := time.Parse(time.RFC3339Nano, until)
	return exampleRunMatches(run, filter) && (until == "" || run.CreatedAt.Before(end))
}
