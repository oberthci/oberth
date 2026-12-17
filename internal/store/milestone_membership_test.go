package store

import (
	"database/sql"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
)

func TestMilestoneMultipleMembershipJSON(t *testing.T) {
	s := testStore(t)
	a := stateport.Action{Actor: "operator"}
	one, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "First grouping"})
	requireOK(t, err)
	two, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Second grouping"})
	requireOK(t, err)
	raw, err := json.Marshal(map[string]any{"kind": "manual", "title": "Shared task", "milestones": []int64{one.ID, two.ID}})
	requireOK(t, err)
	var issue model.Issue
	requireOK(t, json.Unmarshal(raw, &issue))
	issue, err = s.CreateIssue(t.Context(), a, issue)
	requireOK(t, err)
	for _, id := range []int64{one.ID, two.ID} {
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Milestone: id, Limit: 10})
		requireOK(t, err)
		if page.Total != 1 || page.Issues[0].ID != issue.ID {
			t.Fatalf("membership %d lost: %+v", id, page)
		}
	}
}

const fixtureMembershipSQL = `INSERT INTO issue_milestones(issue_id,milestone_id)
 SELECT i.id,m.value FROM issues i,json_each(i.value,'$.milestones') m WHERE m.type='integer';
 UPDATE issues SET value=json_remove(value,'$.milestones');`

func seedFixtureMemberships(t testing.TB, tx *sql.Tx) {
	t.Helper()
	if _, err := tx.ExecContext(t.Context(), fixtureMembershipSQL); err != nil {
		t.Fatal(err)
	}
}

func TestIssueMemberships(t *testing.T) { contracttest.IssueMemberships(t, testStore(t)) }

func TestMilestonePanel(t *testing.T) { contracttest.MilestonePanel(t, testStore(t)) }
