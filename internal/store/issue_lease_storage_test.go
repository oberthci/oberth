package store

import (
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"reflect"
	"strings"
	"testing"
	"time"
)

func legacyLeaseRecord(t *testing.T, full bool) (string, model.Issue, string) {
	t.Helper()
	path, _ := migrationFixturePath(t, 18)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	var raw string
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=90`).Scan(&raw))
	var v model.Issue
	requireOK(t, json.Unmarshal([]byte(raw), &v))
	now := testOptions().Clock()
	v.WorkStatus = ""
	v.Lock = &model.IssueLock{Owner: "holder", Host: "node", AcquiredAt: now, ExpiresAt: now.Add(5 * time.Minute)}
	if full {
		v.Body = ""
		v.Body = strings.Repeat("x", model.IssueBytes-len(encode(v)))
	}
	raw = encode(v)
	if full && len(raw) != model.IssueBytes {
		t.Fatal("fixture is not at the accepted legacy limit", len(raw))
	}
	requireOK(t, model.CheckIssueBudget(v))
	_, err := db.ExecContext(t.Context(), `UPDATE issues SET value=? WHERE id=90`, raw)
	requireOK(t, err)
	return path, v, raw
}
func TestIssueLeaseMigrationIsAdditiveAndBatched(t *testing.T) {
	path, _, before := legacyLeaseRecord(t, false)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	step := currentSchema().migrations[18]
	if step.batch == nil {
		t.Error("lease migration has no bounded restartable data phase")
	}
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	requireOK(t, step.apply(t.Context(), tx))
	var after string
	requireOK(t, tx.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=90`).Scan(&after))
	if after != before {
		t.Fatal("lease layout installation rewrote authored issue data")
	}
}
func TestIssueLeaseMaximumLegacyContentRemainsOperable(t *testing.T) {
	path, before, raw := legacyLeaseRecord(t, true)
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	defer func() { requireOK(t, s.Close()) }()
	var unchanged string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=90`).Scan(&unchanged))
	if unchanged != raw {
		t.Error("migration grew or rewrote the maximum accepted issue")
	}
	a := stateport.Action{Actor: "holder", IssueSession: model.IssueSession{Agent: "holder", Host: "node"}}
	q := stateport.IssueLockRequest{ID: before.ID, Owner: a.Actor, Display: model.IssueLockDisplay{Host: "node"}}
	requireOK(t, s.ChangeIssueLock(t.Context(), a, q))
	got, err := s.Issue(t.Context(), before.ID)
	requireOK(t, err)
	if got.Lock == nil || got.Lock.ExpiresAt != s.options.Clock().Add(model.IssueLeaseDuration) {
		t.Fatal("maximum issue cannot renew", got.Lock)
	}
	q.Release = true
	requireOK(t, s.ChangeIssueLock(t.Context(), a, q))
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=90`).Scan(&unchanged))
	if unchanged != raw {
		t.Fatal("operational lease writes rewrote authored content")
	}
	got, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: before.ID, WorkStatus: new(model.IssueWorkStatus(""))})
	requireOK(t, err)
	if got.Body != before.Body || !reflect.DeepEqual(got.History, before.History) {
		t.Fatal("lease operations truncated retained content")
	}
	requireOK(t, model.CheckIssueBudget(got))
}

func TestIssueLeaseReleasedActiveKeepsStaleWindow(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	a := stateport.Action{Actor: "holder"}
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor}))
	_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, WorkStatus: new(model.IssueWorkStatus(""))})
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor, Release: true}))
	for _, delta := range []time.Duration{2 * time.Hour, time.Nanosecond} {
		now = now.Add(delta)
		got, e := s.Issue(t.Context(), v.ID)
		requireOK(t, e)
		page, e := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{v.Upstream}}, model.IssueFilter{Limit: 10, Workspace: true})
		requireOK(t, e)
		want := got.WorkspaceView(now)
		if len(page.Issues) != 1 || page.Issues[0].View != want || page.Counts.Views[want] != 1 || page.Workspace.Counts.Views[want] != 1 {
			t.Fatal("released active stale observation diverged", want, page)
		}
	}
}
