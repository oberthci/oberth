package store

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Match the production issue population, including retained schema-19 leases.
// Lease times straddle expiry and the active stale delay; no wall-time limits
// are asserted on loaded hosts.
func workspacePerformanceStore(b testing.TB) *Store {
	b.Helper()
	s, err := Create(b.Context(), filepath.Join(b.TempDir(), "state.sqlite"), testOptions())
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	tx, err := s.writer.BeginTx(b.Context(), nil)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	now := s.options.Clock()
	for i := int64(1); i <= 2240; i++ {
		v := workspacePerformanceIssue(i, now)
		if _, err = tx.ExecContext(b.Context(), `INSERT INTO issues(id,revision,upstream,repo,state,value) VALUES(?,1,?,?,?,?)`, i, v.Upstream, v.Repo, v.State, encode(v)); err != nil {
			b.Fatal(err)
		}
		lock, released, observed := workspacePerformanceLease(v, now)
		if _, err = tx.ExecContext(b.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,?)`, i, encode(lock), released, observed); err != nil {
			b.Fatal(err)
		}
	}
	seedFixtureMemberships(b, tx)
	if err = tx.Commit(); err != nil {
		b.Fatal(err)
	}
	return s
}

func workspacePerformanceIssue(i int64, now time.Time) model.Issue {
	v := model.Issue{ID: i, Revision: 1, Kind: model.IssueManual, Title: "workspace performance", Body: strings.Repeat("b", 4096), State: model.IssueClosed, WorkStatus: model.IssueWorkStatus(""), Upstream: "origin", Repo: "origin/team/repo", CreatedAt: now.Add(-48 * time.Hour), UpdatedAt: now.Add(-24 * time.Hour), Milestones: []int64{2231 + i%10}}
	if i > 2035 {
		v.State = model.IssueOpen
		v.WorkStatus = totalsStatus(int(i))
	}
	if i > 2230 {
		v.Kind, v.Repo, v.Milestones = model.IssueMilestone, "", nil
	}
	return v
}

func workspacePerformanceLease(v model.Issue, now time.Time) (model.IssueLock, bool, bool) {
	lock := model.IssueLock{Owner: "worker", Agent: fmt.Sprint("lane", v.ID%12), Host: "node", AcquiredAt: now.Add(-4 * time.Hour), ExpiresAt: now.Add(-time.Hour)}
	released := v.ID%3 == 0 || v.State == model.IssueClosed
	if released {
		lock.EndedAt = new(now.Add(-3 * time.Hour))
	} else if v.ID%2 == 0 {
		lock.ExpiresAt = now.Add(time.Hour)
	}
	observed := v.State == model.IssueOpen && !released
	return lock, released, observed
}

func BenchmarkIssueWorkspaceProduction(b *testing.B) {
	s := workspacePerformanceStore(b)
	f := model.IssueFilter{State: "open", Limit: 50, Workspace: true}
	for b.Loop() {
		page, err := s.ScopedIssues(b.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, f)
		if err != nil || page.Total != 195 || len(page.Issues) != 50 || len(page.Workspace.Milestones) != 10 {
			b.Fatalf("production page: total=%d rows=%d err=%v", page.Total, len(page.Issues), err)
		}
	}
}

func TestIssueWorkspaceProductionQueryCost(t *testing.T) {
	s := workspacePerformanceStore(t)
	scope := upstreamIssueScope(stateport.IssueScope{Upstreams: []string{"origin"}})
	f := model.IssueFilter{State: "open", Limit: 50, Workspace: true}
	tx, err := s.readers.BeginTx(t.Context(), &sql.TxOptions{ReadOnly: true})
	requireOK(t, err)
	defer func() { _ = tx.Rollback() }()
	var work map[int64]model.IssueLock
	measureLeaseRead(t, "lease metadata", func() { work, err = s.issueWork(t.Context(), tx, scope, s.options.Clock()) })
	requireOK(t, err)
	list := issueList{tx: tx, filter: f, in: scope.in, work: work, now: s.options.Clock()}
	facts, err := s.snapshotFacts(t.Context(), tx)
	if err != nil {
		t.Fatal("facts")
	}
	requireOK(t, list.observeWorkspace(t.Context(), s, scope, facts))
	list.set, list.args = issueSet(scope.sql, scope.args, f)
	observed, observedArgs := list.observedSet()
	query := `SELECT id,working FROM (` + observed + `)`
	plan := boundQueryPlan(t, s, query, observedArgs)
	t.Logf("%d observations; workspace observation plan:\n%s", len(work), plan)
	measureLeaseRead(t, "rows", func() { _, err = list.rows(t.Context()) })
	requireOK(t, err)
	measureLeaseRead(t, "totals", func() { err = list.totals(t.Context(), new(stateport.IssuePage)) })
	requireOK(t, err)
	measureLeaseRead(t, "workspace groups", func() { _, err = list.workspaceGroups(t.Context(), scope, s.options.Clock()) })
	requireOK(t, err)
	if strings.Contains(plan, "SCAN w LEFT-JOIN") {
		t.Fatal("each issue scans all lease observations")
	}
	requireOK(t, tx.Rollback())
	filter := model.IssueFilter{State: "open", Limit: 50, Workspace: true}
	for range 2 {
		_, err = s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, filter)
		requireOK(t, err)
	}
	probe := probeQueries(t, s)
	_, err = s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, filter)
	requireOK(t, err)
	for _, q := range probe.take() {
		if strings.Contains(q, "count(*) FILTER") {
			t.Error("warm leased workspace decoded all issue bodies again for totals")
		}
		if strings.Contains(q, "GROUP BY 1,2,3") {
			t.Log("workspace grouping plan:\n" + boundQueryPlan(t, s, q, list.args))
			checkWorkspaceSorterCost(t, s, q, list.args)
		}
	}
}

// EXPLAIN exposes a deterministic cost: body JSON evaluated after SorterData
// means the grouping sorter carries issue bodies, not just scalar facts. This
// spills large authored records to temporary storage at production size.
func checkWorkspaceSorterCost(t *testing.T, s *Store, query string, args []any) {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN "+query, args...)
	requireOK(t, err)
	defer func() { _ = rows.Close() }()
	sorting := false
	for rows.Next() {
		var addr, p1, p2, p3, p5 int
		var op string
		var p4, comment sql.NullString
		requireOK(t, rows.Scan(&addr, &op, &p1, &p2, &p3, &p4, &p5, &comment))
		if op == "SorterData" {
			sorting = true
		}
		if sorting && op == "Function" && strings.HasPrefix(p4.String, "json_extract(") {
			t.Error("workspace grouping sorts authored JSON instead of scalar observations")
		}
	}
	requireOK(t, rows.Err())
}
