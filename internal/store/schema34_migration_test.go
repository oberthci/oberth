package store

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestSchema34RemovesIssueWorkFieldsAndKeepsEvidence(t *testing.T) {
	ctx := t.Context()
	path, _ := migrationFixturePath(t, 32)
	options := testOptions()
	db := pool(path, "rw", options, 1)
	target := currentSchema()
	target.number, target.baseline = 33, baseline33
	requireOK(t, migrate(ctx, db, options.Protocol, target))
	_, err := db.ExecContext(ctx, `UPDATE issues SET priority='high',value=json_set(value,'$.priority','high','$.work_status','waiting','$.waiting_reason','Invented wait','$.waiting_detail','Longer detail') WHERE id=50`)
	requireOK(t, err)
	requireOK(t, db.Close())
	s, err := Open(ctx, path, options)
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	requireOK(t, checkSchema(ctx, s.readers, 34))
	var removed int
	requireOK(t, s.readers.QueryRowContext(ctx, `SELECT count(*) FROM issues WHERE json_type(value,'$.work_status') IS NOT NULL OR json_type(value,'$.waiting_reason') IS NOT NULL OR json_type(value,'$.waiting_detail') IS NOT NULL`).Scan(&removed))
	if removed != 0 {
		t.Fatal("removed durable fields survived", removed)
	}
	v, err := s.Issue(ctx, 50)
	requireOK(t, err)
	if v.Priority != model.IssueHigh {
		t.Fatal("upgrade changed saved priority", v.Priority)
	}
	_, err = s.CreateIssue(ctx, stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "Invented backlog", Priority: model.IssueBacklog, Upstream: "origin"})
	requireOK(t, err)
}
