package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// IssueTabPriorities checks the same dashboard issue reads in both stores.
func IssueTabPriorities(t *testing.T, p MilestonePort) {
	t.Helper()
	root := seedIssueTabs(t, p)
	for _, tc := range []struct {
		name, priority string
		dashboard      bool
		want           [5]int
	}{
		{"dashboard default", "", true, [5]int{3, 2, 1, 1, 1}},
		{"explicit low", "low", true, [5]int{3, 1, 1, 1, 1}},
		{"explicit high and medium", "high,medium", true, [5]int{3, 1, 1, 1, 1}},
		{"explicit all", "high,medium,low", true, [5]int{6, 2, 2, 1, 2}},
		{"explicit none", "none", true, [5]int{0, 0, 0, 1, 0}},
		{"unflagged reads", "", false, [5]int{6, 2, 2, 1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := model.IssueFilter{Priority: tc.priority, WebPriorityDefaults: tc.dashboard, Workspace: true, MatchingMilestones: true, Limit: 20}
			checkIssueTabs(t, p, q, issueTabCounts{milestone: root, tabs: tc.want})
		})
	}
}

func seedIssueTabs(t *testing.T, p MilestonePort) int64 {
	t.Helper()
	a := stateport.Action{Actor: "operator", Caller: actor.Actor{Identity: "operator", Admin: true}}
	root, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Example phase", Upstream: "origin"})
	mustRun(t, err)
	for _, view := range []string{"todo", "in-progress", "idle", "closed", "backlog"} {
		priorities := []model.IssuePriority{model.IssueMedium, model.IssueLow}
		if view == "backlog" {
			priorities = []model.IssuePriority{model.IssueBacklog}
		}
		for _, priority := range priorities {
			issue := model.Issue{Title: "Example task", Kind: model.IssueManual, Upstream: "origin", Priority: priority}
			if priority != model.IssueLow {
				issue.Milestones = []int64{root.ID}
			}
			row, err := p.CreateIssue(t.Context(), a, issue)
			mustRun(t, err)
			setIssueTab(t, p, a, issueTabRow{Issue: row, intendedView: view})
		}
	}
	return root.ID
}

type issueTabRow struct {
	model.Issue
	intendedView string
}

func setIssueTab(t *testing.T, p MilestonePort, a stateport.Action, row issueTabRow) {
	t.Helper()
	req := stateport.IssueLockRequest{ID: row.ID, Owner: a.Actor}
	switch row.intendedView {
	case "in-progress", "idle":
		mustRun(t, p.ChangeIssueLock(t.Context(), a, req))
		if row.intendedView == "idle" {
			req.Release = true
			mustRun(t, p.ChangeIssueLock(t.Context(), a, req))
		}
	case "closed":
		mustRun(t, p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: row.ID, Revision: row.Revision}))
	}
}

type issueTabCounts struct {
	milestone int64
	tabs      [5]int
}

func checkIssueTabs(t *testing.T, p MilestonePort, q model.IssueFilter, want issueTabCounts) {
	t.Helper()
	tabs := [...]string{"open", "in-progress", "idle", "backlog", "closed"}
	for i, tab := range tabs {
		q.View = tab
		page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, q)
		mustRun(t, err)
		if page.Total != want.tabs[i] || len(page.Issues) != want.tabs[i] {
			t.Errorf("%s list has %d rows, total %d, want %d", tab, len(page.Issues), page.Total, want.tabs[i])
		}
		for j, other := range tabs {
			if got := page.Counts.Views[other]; got != want.tabs[j] {
				t.Errorf("%s shows %s count %d, want %d", tab, other, got, want.tabs[j])
			}
		}
		assigned, unassigned := page.MilestoneCounts[want.milestone], page.MilestoneCounts[0]
		if assigned.Count+unassigned.Count != len(page.Issues) || assigned.Total != 5 || assigned.Done != 1 {
			t.Errorf("%s milestone counts %+v and %+v disagree with %d rows or full progress", tab, assigned, unassigned, len(page.Issues))
		}
	}
}
