package store

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestClosedIssuePageReadsClosersTogether(t *testing.T) {
	s := testStore(t)
	at := s.options.Clock()
	ids := []int64{}
	for id := int64(1); id <= 50; id++ {
		v := model.Issue{ID: id, Revision: 1, Kind: model.IssueManual, Title: "Invented closed task", State: model.IssueClosed, Upstream: "origin", Repo: "origin/team/repo", CreatedAt: at, UpdatedAt: at, ClosedAt: &at}
		if id%5 == 0 {
			v.Closer = "imported"
		}
		if id%7 == 0 {
			v.Kind = model.IssueCI
		}
		_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, id, v.Upstream, v.Repo, v.State, encode(v))
		requireOK(t, err)
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO audit(actor,action,resource_type,resource_id,created_at,details,previous,hash) VALUES('invented-closer','issue.close','issue',?,?,'{}','','')`, formatID(id), at.UTC().Format(timestampFormat))
		requireOK(t, err)
		ids = append(ids, id)
	}
	db, meter := meteredReaders(s, true)
	requireOK(t, s.readers.Close())
	s.readers = db
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	defer func() { requireOK(t, tx.Rollback()) }()
	l := issueList{tx: tx, now: at}
	meter.queries.Store(0)
	got, err := l.readRows(t.Context(), ids)
	requireOK(t, err)
	if n := meter.queries.Load(); n > 52 {
		t.Errorf("closed page repeats closer queries: got %d queries, want at most 52 including 50 historical leases", n)
	}
	for _, v := range got {
		want, err := readIssue(t.Context(), tx, v.ID)
		requireOK(t, err)
		requireOK(t, frozenReadClosedBy2658(t.Context(), tx, &want))
		// The list adds derived membership and work labels after the durable read.
		l.rowMemberships(&want)
		want.View = l.views[want.ID]
		want.ObserveListWork()
		a, err := json.Marshal(v)
		requireOK(t, err)
		b, err := json.Marshal(want)
		requireOK(t, err)
		if string(a) != string(b) {
			t.Fatalf("issue %d differs: got %s want %s", v.ID, a, b)
		}
	}
}

func TestIssuePageClosersSeekIndexedEvidence(t *testing.T) {
	s := testStore(t)
	at := s.options.Clock().UTC().Format(timestampFormat)
	keys := [][]any{{0, "origin/team/repo", int64(50), at, "origin/team/repo", "origin", "50"}}
	plan := boundQueryPlan(t, s, issuePageCloserQuery, []any{encode(keys)})
	t.Log(plan)
	if !strings.Contains(plan, "SEARCH e USING INDEX issue_event") || !strings.Contains(plan, "SEARCH audit USING INDEX issue_close_audit") {
		t.Fatal("batch close attribution lost indexed lookups", plan)
	}
}
