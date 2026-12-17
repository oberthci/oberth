package store

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueListTimeScopedMilestoneScalar(t *testing.T) {
	s := testStore(t)
	importIssue(t, s, spec{"origin", "origin/team/repo", "", false, time.Hour}.record(1))
	scope := stateport.IssueScope{Upstreams: []string{"origin/team/repo"}}
	filter := model.IssueFilter{Limit: 10, Workspace: true, WorkspaceMilestone: 1}
	before, err := s.ScopedIssues(t.Context(), scope, filter)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(2,1,'other','other/team/repo','open','{"id":2,"kind":"milestone","due":{}}')`)
	requireOK(t, err)
	after, err := s.ScopedIssues(t.Context(), scope, filter)
	requireOK(t, err)
	a, err := json.Marshal(before)
	requireOK(t, err)
	b, err := json.Marshal(after)
	requireOK(t, err)
	if string(a) != string(b) {
		t.Fatal("out-of-scope milestone changed the workspace")
	}
}

func TestIssueListTimeRetainedReleasedRows(t *testing.T) {
	s := testStore(t)
	seedViewFixture(t, s, viewClaimFixture{status: "released", claim: "never"}, s.options.Clock())
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{Limit: 10, WorkStatus: "released"})
	requireOK(t, err)
	if len(page.Issues) != 1 {
		t.Fatalf("released row missing: %d rows", len(page.Issues))
	}
}

func TestIssueListTimeRetainedReleasedWorkspace(t *testing.T) {
	s := testStore(t)
	seedViewFixture(t, s, viewClaimFixture{status: "released", claim: "never"}, s.options.Clock())
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{Limit: 10, Workspace: true})
	requireOK(t, err)
	if page.Workspace.Counts.Released != 1 {
		t.Fatalf("released workspace count = %d", page.Workspace.Counts.Released)
	}
}

func TestIssueListTimeNestedMilestoneScope(t *testing.T) {
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	root, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Root", Upstream: "origin"})
	requireOK(t, err)
	sub, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Sub", Upstream: "origin", Milestones: []int64{root.ID}})
	requireOK(t, err)
	_, err = s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Visible work", Upstream: "origin", Repo: "origin/team/repo", Milestones: []int64{sub.ID}})
	requireOK(t, err)
	scope := stateport.IssueScope{Upstreams: []string{"origin/team/repo"}}
	p, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{Limit: 10, Workspace: true, Milestone: root.ID, WorkspaceMilestone: root.ID})
	requireOK(t, err)
	if len(p.Issues) != 1 || p.Total != 1 || p.Workspace.Counts.Open != 1 {
		t.Fatalf("visible nested issue missing: rows=%d total=%d open=%d", len(p.Issues), p.Total, p.Workspace.Counts.Open)
	}
}

func TestIssueMilestoneZeroIsNotUnassigned(t *testing.T) {
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	unassigned, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Unassigned work", Upstream: "origin"})
	requireOK(t, err)
	invalid, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Invalid parent", Upstream: "origin"})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issue_milestones(issue_id,milestone_id) VALUES(?,0)`, invalid.ID)
	if err == nil {
		t.Fatal("zero membership bypassed foreign key constraint")
	}
	for _, filter := range []model.IssueFilter{{Unassigned: true, Limit: 10}, {Milestones: []int64{0}, Limit: 10}} {
		set, args := issueSet("1", nil, filter)
		var count int
		requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM (`+set+`)`, args...).Scan(&count))
		if count != 2 {
			t.Fatalf("SQL matched zero parent: %d rows", count)
		}
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, filter)
		requireOK(t, err)
		if page.Total != 2 || len(page.Issues) != 2 || page.Issues[1].ID != unassigned.ID {
			t.Fatalf("zero parent treated as unassigned: %+v", page)
		}
	}
}
