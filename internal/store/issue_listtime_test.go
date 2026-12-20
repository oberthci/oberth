package store

import (
	"encoding/json"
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
			if !strings.Contains(plan, "USING INTEGER PRIMARY KEY") || strings.Contains(plan, "SCAN issues") {
				t.Fatal("body projection lost indexed page lookups", plan)
			}
			var picked []int64
			requireOK(t, json.Unmarshal([]byte(args[0].(string)), &picked))
			if !strings.Contains(query, "json_each(?)") || len(picked) != f.Limit {
				t.Fatal("body projection was not fenced by the ordered ID window", query, picked)
			}
			rows, err := l.rows(t.Context())
			requireOK(t, err)
			if len(rows) != 50 {
				t.Fatal("page size", len(rows))
			}
		})
	}
}

func TestIssueListMixedPathsAgree(t *testing.T) {
	s := listTimeMixedStore(t)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	want := countMixedIssueViews(t, s, scope)
	total := 0
	for _, view := range []string{"in-progress", "idle", "open", "backlog", "closed"} {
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
		if view == "open" || view == "closed" || view == "backlog" {
			total += page.Total
		}
	}
	if total < 2000 {
		t.Fatal("fixture too small", total)
	}
}

func countMixedIssueViews(t *testing.T, s *Store, scope stateport.IssueScope) map[string]int {
	t.Helper()
	want := map[string]int{"open": 0, "in-progress": 0, "idle": 0, "todo": 0, "backlog": 0, "closed": 0}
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
			if (model.IssueFilter{View: model.IssueViewOpen}).MatchesView(row.View) {
				want["open"]++
			}
		}
		if len(page.Issues) == 0 {
			break
		}
		before = page.Issues[len(page.Issues)-1].ID
	}
	return want
}
