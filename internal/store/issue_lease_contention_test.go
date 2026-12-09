package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestIssueReadUsesOneStatement(t *testing.T) {
	s := testStore(t)
	issue := manualIssue(t, s)
	probe := probeQueries(t, s)
	got, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if got.ID != issue.ID || got.Lock != nil {
		t.Fatal("issue read changed", got)
	}
	if queries := probe.take(); len(queries) != 1 {
		t.Fatal("issue read added lease round trips", queries)
	}
}

func TestIssueCASConflictDoesNotAddLeaseRead(t *testing.T) {
	s := testStore(t)
	issue := manualIssue(t, s)
	writer := probeProgressWriter(t, s)
	_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: issue.ID, ExpectedRevision: new(issue.Revision + 1), Body: new("conflict")})
	requireCode(t, err, publicerr.Conflict)
	// One scope read and one issue read, as on the released path.
	if queries := writer.take(); len(queries) != 2 {
		t.Fatal("CAS loser added reads while holding writer", queries)
	}
}

func TestIssueWithoutLeaseDoesNotWriteLeaseMetadata(t *testing.T) {
	s := testStore(t)
	probe := probeProgressWriter(t, s)
	_ = probe.takePrepares()
	a := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "counter"})
	requireOK(t, err)
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Body: new("1")})
	requireOK(t, err)
	for _, query := range probe.takePrepares() {
		if strings.HasPrefix(query, "DELETE FROM issue_leases") || strings.HasPrefix(query, "INSERT INTO issue_leases") || strings.HasPrefix(query, "UPDATE issue_leases") {
			t.Error("plain issue write added lease work while holding writer", query)
		}
	}
}

func TestIssueLeaseWritesDoNotRefreshAuthoredFacts(t *testing.T) {
	s := testStore(t)
	issue := manualIssue(t, s)
	other := manualIssue(t, s)
	a := stateport.Action{Actor: "holder", IssueSession: model.IssueSession{Agent: "lane", Host: "node"}}
	q := stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}
	requireOK(t, s.ChangeIssueLock(t.Context(), a, q))
	q.ID = other.ID
	requireOK(t, s.ChangeIssueLock(t.Context(), a, q))
	_, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{Limit: 10})
	requireOK(t, err)
	probe := probeProgressWriter(t, s)
	facts := s.issueFacts.facts
	if len(facts) != 2 {
		t.Fatal("authored facts were not warmed", len(facts))
	}
	for _, release := range []bool{false, true} {
		q.Release = release
		requireOK(t, s.ChangeIssueLock(t.Context(), a, q))
		for _, query := range probe.take() {
			if strings.Contains(query, "typeof(upstream)") {
				t.Error("lease write decoded authored facts while holding writer", query)
			}
		}
		if len(s.issueFacts.facts) != len(facts) || &s.issueFacts.facts[0] != &facts[0] {
			t.Error("lease write copied authored facts while holding writer")
		}
	}
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Body: new("edited")})
	requireOK(t, err)
	factReads := 0
	for _, query := range probe.take() {
		if strings.Contains(query, "typeof(upstream)") {
			factReads++
		}
	}
	if factReads != 1 {
		t.Fatal("authored edit did not refresh its facts", factReads)
	}
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{Limit: 10, Working: true, Workspace: true})
	requireOK(t, err)
	if page.Total != 1 || page.Counts.Working != 1 || page.Workspace.Counts.Working != 1 || page.Issues[0].Body != "edited" {
		t.Fatal("lease changes or authored edit left stale facts", page)
	}
}

func TestIssueLeasePageReadsWithWriterHeld(t *testing.T) {
	s := testStore(t)
	issue := manualIssue(t, s)
	a := stateport.Action{Actor: "holder"}
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}))
	tx, done, err := s.beginWrite(t.Context())
	requireOK(t, err)
	defer done()
	_, err = tx.ExecContext(t.Context(), `UPDATE issue_leases SET value=json_set(value,'$.agent','uncommitted') WHERE issue_id=?`, issue.ID)
	requireOK(t, err)
	for range 2 {
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Global: true}, model.IssueFilter{Limit: 10, Working: true, Workspace: true})
		requireOK(t, err)
		if len(page.Issues) != 1 || page.Issues[0].Lock.Agent != a.Actor || page.Counts.Working != 1 {
			t.Fatal("page did not use committed lease snapshot", page)
		}
		got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Global: true}, issue.ID)
		requireOK(t, err)
		if got.Lock.Agent != a.Actor {
			t.Fatal("detail observed uncommitted lease", got.Lock)
		}
	}
}
