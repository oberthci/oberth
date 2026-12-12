package store

import (
	"database/sql"
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"
	"time"
)

func TestIssueLeaseIndexedHistoryAndMigrationScale(t *testing.T) {
	t.Parallel()
	s, upstream := leaseHistoryStore(t)
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	checkLeaseQueryPlans(t, tx)
	for _, test := range []struct {
		name  string
		scope issueScope
		want  int
	}{
		{"empty", repositoryIssueScope([]string{}), 0},
		{"empty-upstream", upstreamIssueScope(stateport.IssueScope{Upstreams: []string{}}), 0},
		{"all-current", repositoryIssueScope(nil), 0},
		{"one-issue", issueLeaseScope(1001), 0},
	} {
		measureLeaseRead(t, test.name+" lease metadata read", func() {
			work, e := s.issueWork(t.Context(), tx, test.scope, s.options.Clock())
			requireOK(t, e)
			if len(work) != test.want {
				t.Fatalf("%s: history enlarged current work: %d want%d", test.name, len(work), test.want)
			}
		})
	}
	requireOK(t, tx.Rollback())
	measureLeaseRead(t, "scoped page + workspace", func() {
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{upstream}}, model.IssueFilter{Limit: 50, Workspace: true})
		requireOK(t, err)
		// Released schema-18 locks stay in history without joining the current-work scan.
		if len(page.Issues) > 50 || page.Counts.Working != 0 {
			t.Fatal("bounded page/current counts", len(page.Issues), page.Counts.Working)
		}
	})
}

func TestIssueLeaseBatchRestartsWithoutRewriting(t *testing.T) {
	path, legacy, raw := legacyLeaseRecord(t, false)
	db := pool(path, "rw", testOptions(), 1)
	defer func() { requireOK(t, db.Close()) }()
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	for i := range 70 {
		legacy.ID = int64(1000 + i)
		_, err = tx.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, legacy.ID, legacy.Upstream, legacy.Repo, legacy.State, encode(legacy))
		requireOK(t, err)
	}
	requireOK(t, currentSchema().migrations[18].apply(t.Context(), tx))
	_, copied, err := copyIssueLeases(t.Context(), tx, 0)
	requireOK(t, err)
	if copied != 64 {
		t.Fatal("migration did not stop at its batch bound", copied)
	}
	requireOK(t, tx.Commit())
	requireOK(t, migrate(t.Context(), db, testOptions().Protocol, currentSchema()))
	var after string
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT value FROM issues WHERE id=90`).Scan(&after))
	if raw != after {
		t.Fatal("resume rewrote issue")
	}
	var n int
	requireOK(t, db.QueryRowContext(t.Context(), `SELECT count(*) FROM issue_leases WHERE issue_id=90`).Scan(&n))
	if n != 1 {
		t.Fatal("resume duplicated/lost metadata", n)
	}
}

func leaseHistoryStore(t *testing.T) (*Store, string) {
	t.Helper()
	path, v, _ := legacyLeaseRecord(t, false)
	db := pool(path, "rw", testOptions(), 1)
	tx, err := db.BeginTx(t.Context(), nil)
	requireOK(t, err)
	v.Body = strings.Repeat("x", 64<<10)
	for i := 0; i < 5000; i++ {
		v.ID = int64(1000 + i)
		v.LastWorker = v.Lock
		v.Lock = nil
		v.LastWorker.Agent = fmt.Sprintf("history-%d", i)
		end := testOptions().Clock()
		v.LastWorker.EndedAt = &end
		if i < 32 {
			v.Lock = v.LastWorker
			v.LastWorker = nil
			v.Lock.EndedAt = nil
		}
		_, err = tx.ExecContext(t.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, v.ID, v.Upstream, v.Repo, v.State, encode(v))
		requireOK(t, err)
		if v.Lock == nil {
			v.Lock = v.LastWorker
		}
	}
	_, err = tx.ExecContext(t.Context(), `WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i<50000) INSERT INTO events(repo,kind,dedupe,at,value) SELECT 'origin/team/repo','issue.leased','lease-history-'||i,?,'{}' FROM n`, testOptions().Clock().Format(time.RFC3339Nano))
	requireOK(t, err)
	requireOK(t, tx.Commit())
	measureLeaseRead(t, "schema18->19: 5000 64KiB issues + 50000 lease events", func() { requireOK(t, migrate(t.Context(), db, testOptions().Protocol, currentSchema())) })
	requireOK(t, db.Close())
	s, err := Open(t.Context(), path, testOptions())
	requireOK(t, err)
	t.Cleanup(func() { requireOK(t, s.Close()) })
	return s, v.Upstream

}
func checkLeaseQueryPlans(t *testing.T, tx *sql.Tx) {
	t.Helper()
	for _, q := range []struct{ name, from, params, index string }{
		{"current observations", leaseMembersFrom + "(1)", "", "issue_lease_observation"},
		{"session expansion", relatedLeaseQuery, `[{"agent":"history-1","host":"node"}]`, "SEARCH l USING INDEX issue_lease_session (agent=? AND host=?)"},
	} {
		args := []any{}
		if q.params != "" {
			args = append(args, q.params)
		}
		rows, err := tx.QueryContext(t.Context(), `EXPLAIN QUERY PLAN SELECT issues.id FROM `+q.from, args...)
		requireOK(t, err)
		plans := []string{}
		requireOK(t, deliveryRows(rows, nil, func(rows *sql.Rows) error {
			var id, parent, unused int
			var detail string
			if e := rows.Scan(&id, &parent, &unused, &detail); e != nil {
				return e
			}
			plans = append(plans, detail)
			return nil
		}))
		plan := strings.Join(plans, "; ")
		t.Log(q.name+" query plan:", plan)
		if !strings.Contains(plan, q.index) || strings.Contains(plan, "CORRELATED") {
			t.Fatal("lease read is not indexed", q.name, plan)
		}
	}

}
func measureLeaseRead(t *testing.T, name string, run func()) {
	t.Helper()
	start := time.Now() //nolint:forbidigo // Measure actual cost; liveness uses the injected clock and no timing threshold is asserted.
	run()
	t.Logf("%s: %s", name, time.Since(start)) //nolint:forbidigo // Report measured cost without a wall-clock assertion.
}
