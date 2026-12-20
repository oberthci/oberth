package contracttest

import (
	"context"
	"reflect"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

type MilestonePort interface {
	issueLifecyclePort
	ScopedIssues(context.Context, stateport.IssueScope, model.IssueFilter) (stateport.IssuePage, error)
	DeleteIssue(context.Context, stateport.Action, stateport.IssueClose) error
}

// IssueMilestones checks the durable and in-memory owners against the same graph.
func IssueMilestones(t *testing.T, p MilestonePort) {
	t.Helper()
	a := stateport.Action{Actor: "operator", Caller: actor.Actor{Identity: "operator", Admin: true}}
	root, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "release", Upstream: "origin", Due: "2026-12-31"})
	mustRun(t, err)
	child, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "component", Upstream: "origin", Milestones: []int64{root.ID}})
	mustRun(t, err)
	one, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "one", Upstream: "origin", Repo: "origin/team/one", Milestones: []int64{child.ID}, Labels: []string{" Verified  in Walk ", "verified in walk"}})
	mustRun(t, err)
	two, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "two", Upstream: "origin", Repo: "origin/team/two", Milestones: []int64{root.ID}, Labels: []string{"verified in walk"}})
	mustRun(t, err)
	got := readLifecycleIssue(t, p, one.ID)
	if len(got.Milestones) == 0 || got.Milestones[0] != child.ID || !slices.Equal(got.Labels, []string{"verified in walk"}) {
		t.Fatal("round trip", got)
	}
	for _, patch := range []model.IssuePatch{
		{ID: one.ID, Milestones: []int64{two.ID}},
		{ID: root.ID, Milestones: []int64{root.ID}},
		{ID: root.ID, Milestones: []int64{child.ID}},
		{ID: child.ID, Upstream: new("other")},
		{ID: root.ID, Upstream: new("other")},
		{ID: one.ID, Milestones: []int64{99999}},
		{ID: one.ID, Due: new("2026-12-31")},
	} {
		before := readLifecycleIssue(t, p, patch.ID)
		if _, err := p.UpdateIssue(t.Context(), a, patch); err == nil {
			t.Fatal("bad link accepted", patch)
		}
		if after := readLifecycleIssue(t, p, patch.ID); !reflect.DeepEqual(before, after) {
			t.Fatal("refusal wrote an issue", after)
		}
	}
	_, err = p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "too deep", Upstream: "origin", Milestones: []int64{child.ID}})
	if err == nil {
		t.Fatal("third milestone level accepted")
	}
	checkMilestonePages(t, p, root, one)
	checkMilestoneParentMove(t, p, root)
	checkMilestoneClosing(t, p, []model.Issue{root, child, one, two})
}

func checkMilestoneParentMove(t *testing.T, p MilestonePort, root model.Issue) {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	other, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "other root", Upstream: root.Upstream})
	mustRun(t, err)
	_, err = p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: root.ID, Milestones: []int64{other.ID}})
	if err == nil || publicerr.Classify(err).Reason() != "milestones nest one level deep" {
		t.Fatal("moved a parent with milestone children", err)
	}
	if after := readLifecycleIssue(t, p, root.ID); !reflect.DeepEqual(root, after) {
		t.Fatal("refused parent move wrote an issue", after)
	}
	mustRun(t, p.DeleteIssue(t.Context(), a, stateport.IssueClose{ID: other.ID, Revision: other.Revision}))
}

func checkMilestonePages(t *testing.T, p MilestonePort, root, one model.Issue) {
	t.Helper()
	checkMilestoneKinds(t, p, root)
	for _, scope := range []stateport.IssueScope{{Global: true}, {Upstreams: []string{one.Repo}}} {
		page, err := p.ScopedIssues(t.Context(), scope, model.IssueFilter{Milestone: root.ID, Label: "VERIFIED in walk", State: "all", Limit: 10})
		mustRun(t, err)
		want := 2
		if scope.Upstreams != nil {
			want = 1
		}
		if len(page.Issues) != want || page.Total != want || page.Counts.Open != want {
			t.Fatal("scoped descendants or counts", page)
		}
		if want == 1 && page.Issues[0].ID != one.ID {
			t.Fatal("invisible child listed", page)
		}
	}
}

func checkMilestoneClosing(t *testing.T, p MilestonePort, issues []model.Issue) {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	root, child, one, two := issues[0], issues[1], issues[2], issues[3]
	request := func(v model.Issue) stateport.IssueClose { return stateport.IssueClose{ID: v.ID, Revision: v.Revision} }
	for _, v := range []model.Issue{root, child} {
		mustRun(t, p.CloseIssue(t.Context(), a, request(v)))
	}
	root = readLifecycleIssue(t, p, root.ID)
	child = readLifecycleIssue(t, p, child.ID)
	if err := p.DeleteIssue(t.Context(), a, request(root)); err == nil {
		t.Fatal("referenced milestone deleted")
	}
	for _, v := range []model.Issue{one, two} {
		mustRun(t, p.CloseIssue(t.Context(), a, request(v)))
	}
	// Closed milestones remain plain grouping for open and reopened children.
	one = readLifecycleIssue(t, p, one.ID)
	mustRun(t, p.ReopenIssue(t.Context(), a, request(one)))
	one = readLifecycleIssue(t, p, one.ID)
	mustRun(t, p.CloseIssue(t.Context(), a, request(one)))
	checkClosedIssueCounts(t, p)
	checkClosedMilestoneLinks(t, p, root)
	mustRun(t, p.ReopenIssue(t.Context(), a, request(root)))
	cleared, err := p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: two.ID, Milestones: []int64{}, Labels: []string{}})
	mustRun(t, err)
	if len(cleared.Milestones) != 0 || len(cleared.Labels) != 0 {
		t.Fatal("clear lost", cleared)
	}
}

func checkClosedMilestoneLinks(t *testing.T, p MilestonePort, root model.Issue) {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	for _, kind := range []model.IssueKind{model.IssueManual, model.IssueMilestone} {
		v, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: kind, Title: "linked", Upstream: root.Upstream, Milestones: []int64{root.ID}})
		mustRun(t, err)
		v, err = p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Milestones: []int64{root.ID}})
		mustRun(t, err)
		mustRun(t, p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
		v = readLifecycleIssue(t, p, v.ID)
		mustRun(t, p.ReopenIssue(t.Context(), a, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
	}
}

func checkMilestoneKinds(t *testing.T, p MilestonePort, root model.Issue) {
	t.Helper()
	for _, query := range []model.IssueFilter{
		{State: "all", Limit: 10},
		{State: "all", Limit: 10, Query: "o"},
		{State: "all", Limit: 10, Milestone: root.ID},
		{State: "all", Limit: 10, Kind: model.IssueMilestone},
	} {
		page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, query)
		mustRun(t, err)
		if len(page.Issues) != 2 || page.Total != 2 || page.Counts.Open != 2 || page.Counts.Views[model.IssueViewTodo] != 2 {
			t.Fatal("milestone kind changed issue totals", query, page)
		}
		for _, row := range page.Issues {
			if (row.Kind == model.IssueMilestone) != (query.Kind == model.IssueMilestone) {
				t.Fatal("unexpected milestone row", query, row)
			}
		}
	}
}

func checkClosedIssueCounts(t *testing.T, p MilestonePort) {
	t.Helper()
	page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{State: "closed", Limit: 10})
	mustRun(t, err)
	if len(page.Issues) != 2 || page.Total != 2 || page.Counts.Closed != 2 || page.Counts.Open != 0 {
		t.Fatal("closed milestones counted as issues", page)
	}
}
