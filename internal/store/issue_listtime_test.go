package store

import (
	"database/sql"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func listTimeRead(t *testing.T, s *Store, f model.IssueFilter) issueList {
	t.Helper()
	scope := upstreamIssueScope(stateport.IssueScope{Upstreams: []string{"origin"}})
	tx, err := s.readers.BeginTx(t.Context(), nil)
	requireOK(t, err)
	t.Cleanup(func() { _ = tx.Rollback() })
	facts, err := s.snapshotFacts(t.Context(), tx)
	if err != nil {
		t.Fatal("facts unavailable")
	}
	facts, delivery, err := s.snapshotDelivery(t.Context(), tx, facts, scope)
	requireOK(t, err)
	l := issueList{tx: tx, filter: f, in: scope.in, now: s.options.Clock(), delivery: delivery}
	l.set, l.args = issueSet(scope.sql, scope.args, f)
	requireOK(t, l.observeWorkspace(t.Context(), s, scope, facts))
	return l
}

func TestIssueListPagePlan(t *testing.T) {
	s := listTimeStore(t)
	for _, f := range []model.IssueFilter{{Limit: 50}, {State: "open", Limit: 50}, {State: "closed", Limit: 50}, {Repo: "origin/team/repo", Limit: 50}} {
		t.Run(fmt.Sprintf("%s-%s", f.State, f.Repo), func(t *testing.T) {
			l := listTimeRead(t, s, f)
			query, args := l.pageQuery()
			plan := boundQueryPlan(t, s, query, args)
			t.Log(plan)
			if !strings.Contains(plan, "USING INTEGER PRIMARY KEY") || strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
				t.Fatal("page lost indexed order", plan)
			}
			if strings.Contains(query, "json_extract") || strings.Contains(query, "JOIN views") {
				t.Fatal("page selection reads authored bodies or joins views", query)
			}
			if !strings.Contains(query, "SELECT id FROM issues") || strings.Index(query, "LIMIT ?") > strings.LastIndex(query, "ORDER BY") {
				t.Fatal("body fetch precedes the bounded ID page", query)
			}
			checkListBodyAfterPage(t, s, query, args)
			rows, err := l.rows(t.Context())
			requireOK(t, err)
			if len(rows) != 50 {
				t.Fatal("page size", len(rows))
			}
		})
	}
}

func checkListBodyAfterPage(t *testing.T, s *Store, query string, args []any) {
	t.Helper()
	var root int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT rootpage FROM sqlite_schema WHERE name='issues'`).Scan(&root))
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN "+query, args...)
	requireOK(t, err)
	defer func() { _ = rows.Close() }()
	cursors := map[int]bool{}
	limited, body := false, 0
	for rows.Next() {
		var addr, p1, p2, p3, p5 int
		var op string
		var p4, comment sql.NullString
		requireOK(t, rows.Scan(&addr, &op, &p1, &p2, &p3, &p4, &p5, &comment))
		if op == "OpenRead" && p2 == root {
			cursors[p1] = true
		}
		if op == "DecrJumpZero" {
			limited = true
		}
		if op == "Column" && cursors[p1] && p2 == 5 {
			body++
			if !limited {
				t.Error("body read before bounded ID page", addr)
			}
		}
	}
	requireOK(t, rows.Err())
	if body != 1 {
		t.Fatal("expected one paged body fetch", body)
	}
}

func TestIssueListMixedPathsAgree(t *testing.T) {
	s := listTimeMixedStore(t)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	want := map[string]int{}
	for before := int64(0); ; {
		page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{State: "all", Limit: 200, Before: before, Workspace: true})
		requireOK(t, err)
		for _, row := range page.Issues {
			detail, err := s.ScopedIssue(t.Context(), scope, row.ID)
			requireOK(t, err)
			delivery, err := s.IssueDelivery(t.Context(), scope, []int64{row.ID})
			requireOK(t, err)
			detail.Delivery = delivery[row.ID]
			if view := detail.WorkspaceView(s.options.Clock()); view != row.View {
				t.Fatalf("detail/list %d: %s/%s", row.ID, view, row.View)
			}
			want[row.View]++
		}
		if len(page.Issues) == 0 {
			break
		}
		before = page.Issues[len(page.Issues)-1].ID
	}
	total := 0
	for _, view := range []string{"working", "review", "blocked", "idle", "merged", "backlog", "closed"} {
		if want[view] == 0 {
			t.Fatal("mixed fixture misses", view)
		}
		page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: view, State: "all", Limit: 200, Workspace: true})
		requireOK(t, err)
		if page.Total != want[view] || !reflect.DeepEqual(page.Counts.Views, want) || !reflect.DeepEqual(page.Workspace.Counts.Views, want) {
			t.Fatalf("%s paths disagree: total %d want %d counts %v workspace %v", view, page.Total, want[view], page.Counts.Views, page.Workspace.Counts.Views)
		}
		direct, err := s.Issues(t.Context(), nil, model.IssueFilter{View: view, State: "all", Limit: 200})
		requireOK(t, err)
		if !reflect.DeepEqual(direct, page.Issues) {
			t.Fatal("repository and upstream list paths differ", view)
		}
		compareLeaseFactTotals(t, s, upstreamIssueScope(scope), model.IssueFilter{View: view, State: "all", Limit: 200})
		total += page.Total
	}
	if total < 2000 {
		t.Fatal("fixture too small", total)
	}
}
