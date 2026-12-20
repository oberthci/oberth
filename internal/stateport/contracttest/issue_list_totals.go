package contracttest

import (
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type issueListFixture struct {
	root, live, idle, todo, backlog, closed int64
}

func seedIssueList(t *testing.T, f AdministrationFixture) issueListFixture {
	t.Helper()
	a := stateport.Action{Actor: "operator", Caller: actor.Actor{Identity: "operator", Admin: true}}
	add := func(v model.Issue) model.Issue {
		row, err := f.Port.CreateIssue(t.Context(), a, v)
		mustRun(t, err)
		return row
	}
	root := add(model.Issue{Kind: model.IssueMilestone, Upstream: "origin", Title: "Grouping"})
	live := add(model.Issue{Kind: model.IssueManual, Upstream: "origin", Repo: administrativeRepo,
		Title: "Copper fixture", ShortTitle: "Brief note", Body: "Folding material", Labels: []string{"fixture-ready", "priority-a"},
		Priority: model.IssueLow, Milestones: []int64{root.ID}})
	idle := add(model.Issue{Kind: model.IssueManual, Upstream: "origin", Repo: administrativeRepo,
		Title: "Copper idle", Body: "Folding material", Labels: []string{"fixture-ready"}, Priority: model.IssueHigh, Milestones: []int64{root.ID}})
	todo := add(model.Issue{Kind: model.IssueManual, Upstream: "origin", Title: "Copper todo", Priority: model.IssueHigh})
	backlog := add(model.Issue{Kind: model.IssueManual, Upstream: "origin", Title: "Copper backlog", Priority: model.IssueBacklog})
	closed := add(model.Issue{Kind: model.IssueManual, Upstream: "origin", Title: "Copper closed", Milestones: []int64{root.ID}})
	add(model.Issue{Kind: model.IssueManual, Upstream: "other", Title: "Copper hidden", Priority: model.IssueHigh})

	work := f.Port.(issueLifecyclePort)
	claim := stateport.IssueLockRequest{Owner: a.Actor, Agent: "maker", Display: model.IssueLockDisplay{Host: "node"}}
	a.IssueSession = model.IssueSession{Owner: claim.Owner, Agent: claim.Agent, Host: claim.Display.Host}
	claim.ID = live.ID
	mustRun(t, work.ChangeIssueLock(t.Context(), a, claim))
	claim.ID = idle.ID
	mustRun(t, work.ChangeIssueLock(t.Context(), a, claim))
	claim.Release = true
	mustRun(t, work.ChangeIssueLock(t.Context(), a, claim))
	mustRun(t, work.CloseIssue(t.Context(), a, stateport.IssueClose{ID: closed.ID, Revision: closed.Revision}))
	return issueListFixture{root.ID, live.ID, idle.ID, todo.ID, backlog.ID, closed.ID}
}

func listIssues(t *testing.T, f AdministrationFixture, q model.IssueFilter) stateport.IssuePage {
	t.Helper()
	if q.Limit == 0 {
		q.Limit = 50
	}
	page, err := f.Port.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, q)
	mustRun(t, err)
	return page
}

func pageIDs(page stateport.IssuePage) []int64 {
	ids := []int64{}
	for _, r := range page.Issues {
		ids = append(ids, r.ID)
	}
	return ids
}

func checkIssueListCounts(t *testing.T, f AdministrationFixture) {
	r := seedIssueList(t, f)
	cases := []struct {
		name   string
		filter model.IssueFilter
		ids    []int64
	}{
		{"open default", model.IssueFilter{}, []int64{r.live, r.idle, r.todo}},
		{"in progress", model.IssueFilter{View: model.IssueViewInProgress}, []int64{r.live}},
		{"idle", model.IssueFilter{View: model.IssueViewIdle}, []int64{r.idle}},
		{"backlog ignores priority", model.IssueFilter{View: model.IssueViewBacklog, Priority: "high"}, []int64{r.backlog}},
		{"closed", model.IssueFilter{View: model.IssueViewClosed}, []int64{r.closed}},
		{"priority", model.IssueFilter{Priority: "high,medium"}, []int64{r.idle, r.todo}},
		{"empty priority selection", model.IssueFilter{Priority: "none"}, nil},
		{"milestones", model.IssueFilter{Milestones: []int64{r.root}}, []int64{r.live, r.idle}},
		{"unassigned", model.IssueFilter{Milestones: []int64{0}}, []int64{r.todo}},
		{"label", model.IssueFilter{Labels: []string{"TURE-re", "rity-a"}}, []int64{r.live}},
		{"agent", model.IssueFilter{Agent: "KER@NO"}, []int64{r.live, r.idle}},
		{"repo", model.IssueFilter{Repo: administrativeRepo}, []int64{r.live, r.idle}},
		{"words", model.IssueFilter{Query: "folding brief Copper"}, []int64{r.live}},
		{"combined", model.IssueFilter{View: model.IssueViewInProgress, Priority: "low", Milestones: []int64{r.root},
			Labels: []string{"fixture", "rity"}, Agent: "maker@node", Repo: administrativeRepo, Query: "folding brief"}, []int64{r.live}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			page := listIssues(t, f, tc.filter)
			if !slices.Equal(pageIDs(page), tc.ids) || page.Total != len(tc.ids) {
				t.Fatalf("rows %v total %d want %v", pageIDs(page), page.Total, tc.ids)
			}
		})
	}
	checkIssueFacetCounts(t, f, r)
	checkEmptyIssuePriority(t, f)
}

func checkEmptyIssuePriority(t *testing.T, f AdministrationFixture) {
	t.Helper()
	none := listIssues(t, f, model.IssueFilter{Priority: "none"})
	if none.Total != 0 || none.Counts.Views[model.IssueViewOpen] != 0 || none.Counts.Priorities["high"] != 2 {
		t.Fatal("empty priority selection removed its independent facets", none)
	}
	backlog := listIssues(t, f, model.IssueFilter{View: model.IssueViewBacklog, Priority: "none"})
	if backlog.Total != 1 || backlog.Counts.Views[model.IssueViewBacklog] != 1 || backlog.Counts.Priorities["high"] != 2 {
		t.Fatal("backlog did not retain open priority facets", backlog)
	}
	closed := listIssues(t, f, model.IssueFilter{View: model.IssueViewClosed})
	if len(closed.Issues) != 1 || closed.Issues[0].ClosedBy != "operator" || closed.Issues[0].ClosedAt == nil {
		t.Fatal("closed row lost native closing facts", closed)
	}
}

func checkIssueFacetCounts(t *testing.T, f AdministrationFixture, r issueListFixture) {
	t.Helper()
	filtered := listIssues(t, f, model.IssueFilter{Priority: "low", View: model.IssueViewInProgress, Query: "copper", Milestones: []int64{r.root}})
	if filtered.Counts.Views[model.IssueViewOpen] != 1 || filtered.Counts.Low != 1 || filtered.Counts.High != 0 {
		t.Fatal("filters disagree with view or priority counts", filtered.Counts)
	}
	high := listIssues(t, f, model.IssueFilter{Priority: "high", View: model.IssueViewInProgress})
	if high.Total != 0 || high.Counts.Low != 1 || high.Counts.Views[model.IssueViewIdle] != 1 {
		t.Fatal("a facet filtered itself", high)
	}
	if filtered.MilestoneCounts[r.root] != (model.IssueMilestoneCount{Count: 1, Done: 1, Total: 3}) {
		t.Fatal("milestone progress and matching count differ", filtered.MilestoneCounts)
	}
	unassigned := listIssues(t, f, model.IssueFilter{Milestones: []int64{r.root}})
	if unassigned.MilestoneCounts[0] != (model.IssueMilestoneCount{Count: 1, Total: 2}) {
		t.Fatal("unassigned count retained the milestone filter", unassigned.MilestoneCounts)
	}
}

func checkIssueListPaging(t *testing.T, f AdministrationFixture) {
	r := seedIssueList(t, f)
	first := listIssues(t, f, model.IssueFilter{Limit: 2})
	older := listIssues(t, f, model.IssueFilter{Limit: 2, Before: r.idle})
	newer := listIssues(t, f, model.IssueFilter{Limit: 2, After: r.todo})
	if !slices.Equal(pageIDs(first), []int64{r.live, r.idle}) || !slices.Equal(pageIDs(older), []int64{r.todo}) ||
		!slices.Equal(pageIDs(newer), pageIDs(first)) || older.Offset != 2 || older.Total != 3 {
		t.Fatal("cursor order differs from state/priority order", pageIDs(first), pageIDs(older), pageIDs(newer))
	}
	if _, err := f.Port.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Limit: 3, Before: r.live, After: r.idle}); err == nil {
		t.Fatal("both cursors accepted")
	}
}
