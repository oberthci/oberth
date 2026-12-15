package contracttest

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// MilestoneCompletion pins progress and closure evidence for every milestone state.
func MilestoneCompletion(t *testing.T, p MilestonePort) {
	t.Helper()
	a := stateport.Action{Actor: "operator"}
	root, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Completion plan", Upstream: "origin"})
	mustRun(t, err)
	child, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Nested plan", Upstream: "origin", Milestone: &root.ID})
	mustRun(t, err)
	task, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Completion task", Upstream: "origin", Milestone: &child.ID})
	mustRun(t, err)
	for _, issue := range []model.Issue{root, child} {
		mustRun(t, p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
	}
	assertMilestoneCompletion(t, p, milestoneCompletion{root.ID, child.ID, 1, 0, nil})
	mustRun(t, p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: task.ID, Revision: task.Revision}))
	task = readLifecycleIssue(t, p, task.ID)
	assertMilestoneCompletion(t, p, milestoneCompletion{root.ID, child.ID, 0, 1, task.ClosedAt})
	_, err = p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: task.ID, Body: new("Later wording edit")})
	mustRun(t, err)
	assertMilestoneCompletion(t, p, milestoneCompletion{root.ID, child.ID, 0, 1, task.ClosedAt})
	task = readLifecycleIssue(t, p, task.ID)
	mustRun(t, p.ReopenIssue(t.Context(), a, stateport.IssueClose{ID: task.ID, Revision: task.Revision}))
	assertMilestoneCompletion(t, p, milestoneCompletion{root.ID, child.ID, 1, 0, nil})
}

type milestoneCompletion struct {
	root, child  int64
	open, closed int
	at           *time.Time
}

func assertMilestoneCompletion(t *testing.T, p MilestonePort, want milestoneCompletion) {
	root, child, open, closed, at := want.root, want.child, want.open, want.closed, want.at
	t.Helper()
	page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Workspace: true, State: "all", Limit: 10})
	mustRun(t, err)
	if page.Workspace == nil || len(page.Workspace.Milestones) != 2 {
		t.Fatal("milestone hidden", page.Workspace)
	}
	for _, m := range page.Workspace.Milestones {
		if m.ID != root && m.ID != child {
			t.Fatal("unexpected milestone", m)
		}
		if m.Counts == nil || m.Counts.Open != open || m.Counts.Closed != closed {
			t.Fatal("closed milestone lost progress", m)
		}
		assertMilestoneClosure(t, m, at)
	}
}

func assertMilestoneClosure(t *testing.T, m model.MilestoneProgress, at *time.Time) {
	t.Helper()
	body, err := json.Marshal(m)
	mustRun(t, err)
	var wire struct {
		LastClosedAt *time.Time `json:"last_closed_at"`
	}
	mustRun(t, json.Unmarshal(body, &wire))
	if (at == nil) != (wire.LastClosedAt == nil) || at != nil && !at.Equal(*wire.LastClosedAt) {
		t.Fatal("completion must use child closure, not later edits", string(body), at)
	}
}
