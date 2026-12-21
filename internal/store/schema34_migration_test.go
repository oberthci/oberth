package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestSchema34RemovesIssueWorkFieldsAndKeepsEvidence(t *testing.T) {
	ctx := t.Context()
	path, fixture := migrationFixturePath(t, 33)
	options := testOptions()
	writer := pool(path, "rw", options, 1)
	_, err := writer.ExecContext(ctx, `INSERT INTO events(repo,kind,dedupe,at,value)
 VALUES('origin/team/repo','issue.updated','legacy-issue-work','2026-11-16T12:00:00Z',?)`,
		`{"issue_id":50,"data":[{"kind":"note","summary":"Invented note"},{"kind":"work-status","status":"waiting"},{"kind":"holder","actor":"operator"}]}`)
	requireOK(t, err)
	before := migrationPreservedRows(t, writer)
	requireOK(t, writer.Close())
	delete(before, "events")

	s, err := Open(ctx, path, options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	requireOK(t, checkSchema(ctx, s.readers, Schema))
	assertMigrationPreservedRows(t, s.readers, before)
	assertMigrationRecords(t, s, fixture)
	var removed int
	requireOK(t, s.readers.QueryRowContext(ctx, `SELECT count(*) FROM issues WHERE json_type(value,'$.work_status') IS NOT NULL OR json_type(value,'$.waiting_reason') IS NOT NULL OR json_type(value,'$.waiting_detail') IS NOT NULL`).Scan(&removed))
	if removed != 0 {
		t.Fatal("removed durable fields survived", removed)
	}
	var activity string
	requireOK(t, s.readers.QueryRowContext(ctx, `SELECT json_extract(value,'$.data') FROM events WHERE dedupe='legacy-issue-work'`).Scan(&activity))
	want := `[{"kind":"note","summary":"Invented note"},{"kind":"holder","actor":"operator"}]`
	if activity != want {
		t.Fatal("migration changed surviving issue activity", activity)
	}
	v, err := s.Issue(ctx, 50)
	requireOK(t, err)
	if v.Priority != model.IssueHigh {
		t.Fatal("upgrade changed saved priority", v.Priority)
	}
	_, err = s.CreateIssue(ctx, stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "Invented backlog", Priority: model.IssueBacklog, Upstream: "origin"})
	requireOK(t, err)
}

func TestIssueActivityAndCloseAttributionUseIndexes(t *testing.T) {
	s := testStore(t)
	at := s.options.Clock().UTC().Format(timestampFormat)
	repo := "origin/team/repo"
	events := boundQueryPlan(t, s, issueActivityQuery, []any{repo, int64(50), repo, "origin", model.IssueActivityLimit})
	if !strings.Contains(events, "SEARCH e USING INDEX issue_event") {
		t.Fatal("issue activity lacks an indexed lookup", events)
	}
	closer := boundQueryPlan(t, s, issueNativeCloserQuery, []any{repo, int64(50), at, repo, "origin", "50", at})
	if !strings.Contains(closer, "SEARCH e USING INDEX issue_event") || !strings.Contains(closer, "SEARCH audit USING INDEX issue_close_audit") {
		t.Fatal("closing attribution lacks indexed evidence lookups", closer)
	}
}
