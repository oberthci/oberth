package api_test

import (
	"context"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	storefake "github.com/oberthci/oberth/internal/stateport/fake"
)

// browserNow is the example browser's fixed clock.
func browserNow() time.Time { return time.Date(2026, 11, 16, 20, 22, 0, 0, time.UTC) }

// exampleIssues are the issue list's fixed records, newest last: 64 open
// across the issue views and 8 closed, in three repositories, one
// upstream and the installation. #70 is an active issue three hours
// untouched, #68 a todo 26 hours untouched (both stale under 24h and 2h),
// an agent holds #71's lock for three more minutes, and #65's title is too
// long for one line.
func exampleIssues() []model.Issue {
	titles := []string{"Flaky timeout in the cache warm-up", "Retry the forge push after a refused ref", "Document the release route for tags", "Shorten the admission refusal text", "Index the run list by repository", "Release notes miss the image digest", "Log tail drops the last partial line", "Schedule pause survives an upgrade"}
	places := []struct{ upstream, repo string }{{"origin", "origin/team/api"}, {"origin", "origin/team/web"}, {"mirror", "mirror/tools/cli"}, {"origin", ""}, {"", ""}}
	now, out := browserNow(), []model.Issue{}
	for id := int64(1); id <= 72; id++ {
		place := places[id%5]
		v := model.Issue{Priority: model.IssueMedium, ID: id, Revision: 1, Kind: model.IssueManual, Title: titles[id%8], State: model.IssueOpen, Upstream: place.upstream, Repo: place.repo, Occurrences: 1, UpdatedAt: now.Add(-time.Duration(73-id) * 20 * time.Minute)}
		if id%9 == 3 {
			v.State, v.ClosedAt, v.ClosedBy = model.IssueClosed, new(v.UpdatedAt), "closer"
		}
		if id%6 == 1 {
			v.Kind, v.Branch, v.Occurrences = model.IssueCI, "main", 3
		}
		out = append(out, v)
	}
	out[68].Priority = model.IssueBacklog
	out[69].UpdatedAt = now.Add(-3 * time.Hour)
	out[69].LastWorker = &model.IssueLock{Agent: "previous-worker", Owner: "previous-worker", EndedAt: new(now.Add(-3 * time.Hour)), ExpiresAt: now.Add(-3 * time.Hour)}
	out[67].UpdatedAt = now.Add(-26 * time.Hour)
	out[70].Lock = &model.IssueLock{Owner: "agent-b", Agent: "agent-b", Vendor: "chatgpt", Host: "builder", Account: "dev*@ex*.com", AcquiredAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(3 * time.Minute)}
	out[64].Title = "Retry the forge push after a refused ref when the remote rejects the pack because a protected branch rule changed between the fetch and the push"
	out[41].Title, out[41].Lock = "Flaky test in pkg/check", &model.IssueLock{Owner: "editor", Agent: "editor", ExpiresAt: now.Add(5 * time.Minute)}
	for i := range out {
		out[i].CreatedAt = out[i].UpdatedAt.Add(-time.Hour)
		out[i].View = out[i].WorkspaceView(now)
	}
	return out
}

func exampleIssueView(store *storefake.Runs) apicontract.HandlerFunc[apicontract.IssueListArgs, apicontract.IssuePage] {
	return func(_ context.Context, who apicontract.Caller, q apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
		limit := q.Limit
		if limit == 0 {
			limit = 50
		}
		filter := model.IssueFilter{View: q.View, Priority: q.Priority, Labels: q.Labels, Agent: q.Agent, Repo: q.Repo, Query: q.Query,
			Before: q.Before, After: q.After, Limit: limit, Milestones: q.Milestones, Unassigned: q.Unassigned, Workspace: q.Workspace,
			MilestoneState: q.MilestoneState, MilestoneLimit: q.MilestoneLimit, MilestoneBefore: q.MilestoneBefore, MilestoneAfter: q.MilestoneAfter}
		return func(ctx context.Context) (apicontract.IssuePage, error) {
			scope := stateport.IssueScope{Upstreams: q.Upstreams, Global: true}
			result, err := store.ScopedIssues(ctx, scope, filter)
			page := apicontract.IssuePage{Issues: result.Issues, Offset: result.Offset, Total: result.Total, Counts: result.Counts, Suggestions: result.Suggestions}
			if err != nil {
				return page, err
			}
			online := model.OnlineAgents(result.LeaseAgents, q.Workspace && who.PassiveRead)
			page.Agents = &online
			for i := range page.Issues {
				page.Issues[i].Body = ""
			}
			addExampleCursors(&page)
			if result.Workspace != nil {
				addExampleMilestones(&page, result.Workspace)
				page.UnassignedCount = new(result.MilestoneCounts[0].Count)
			}
			return page, nil
		}, nil
	}
}

func addExampleCursors(page *apicontract.IssuePage) {
	n := len(page.Issues)
	if n > 0 && page.Offset > 0 {
		page.NextAfter = page.Issues[0].ID
	}
	if n > 0 && page.Offset+n < page.Total {
		page.NextBefore = page.Issues[n-1].ID
	}
}

func addExampleMilestones(page *apicontract.IssuePage, workspace *model.IssueWorkspace) {
	page.Milestones, page.MilestonesOffset, page.MilestonesTotal = &[]apicontract.IssueMilestoneRow{}, &workspace.Offset, &workspace.Total
	page.MilestoneNextBefore, page.MilestoneNextAfter = workspace.Before, workspace.After
}

func exampleIssueStore() *storefake.Runs {
	store := storefake.NewRuns(browserNow)
	for _, issue := range exampleIssues() {
		store.SeedIssue(issue)
	}
	return store
}

func exampleIssueUpdate(store *storefake.Runs) apicontract.HandlerFunc[apicontract.IssueUpdateArgs, apicontract.IssueResult] {
	return func(_ context.Context, who apicontract.Caller, q apicontract.IssueUpdateArgs) (apicontract.Call[apicontract.IssueResult], error) {
		return func(ctx context.Context) (apicontract.IssueResult, error) {
			patch := model.IssuePatch{ID: q.ID, ExpectedRevision: q.ExpectedRevision}
			if q.Priority != nil {
				patch.Priority = new(model.IssuePriority(*q.Priority))
			}
			issue, err := store.UpdateIssue(ctx, stateport.Action{Actor: who.Actor.Identity}, patch)
			return apicontract.IssueResult{ID: issue.ID, Issue: &issue}, err
		}, nil
	}
}

func TestUIExampleIssuesWorkspace(t *testing.T) {
	for _, workspace := range []bool{false, true} {
		for _, upstreams := range [][]string{nil, {"origin"}, {"mirror"}} {
			q := apicontract.IssueListArgs{Workspace: workspace, View: "open", Limit: 1, Upstreams: upstreams}
			call, err := exampleIssueView(exampleIssueStore())(t.Context(), apicontract.Caller{}, q)
			if err != nil {
				t.Fatal(err)
			}
			page, err := call(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if workspace != (page.Milestones != nil) || workspace != (page.UnassignedCount != nil) {
				t.Fatal("workspace fields differ from request")
			}
			if workspace && (len(*page.Milestones) != 0 || len(page.Issues) != 1 || *page.UnassignedCount != page.Total || page.Total <= 1) {
				t.Fatal("unassigned count must cover every match before paging")
			}
		}
	}
}
