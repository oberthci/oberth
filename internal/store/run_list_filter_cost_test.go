package store

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunListRefAggregatesSeekMatchingHistory(t *testing.T) {
	for _, count := range []int{861, 8000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := testStore(t)
			seedUncachedRunList(t, s, count)
			for _, analyzed := range []bool{false, true} {
				if analyzed {
					_, err := s.writer.ExecContext(t.Context(), "ANALYZE")
					requireOK(t, err)
				}
				f := uncachedRunListFilters()[0].filter
				f.Ref = "refs/heads/held"
				q, args := runListAggregateQuery(f, 0)
				rows, scans, steps := holdSQLWork(t, s, q, args)
				t.Logf("analyzed=%t rows=%d fullscan=%d steps=%d plan=%s", analyzed, rows, scans, steps, boundQueryPlan(t, s, q, args))
				if rows != 1 || scans > 100 || steps > 2000 {
					t.Errorf("ref aggregates walk unrelated history: rows=%d fullscan=%d steps=%d", rows, scans, steps)
				}
			}
		})
	}
}

func TestRunListWindowCandidatesStayInSequenceOrder(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 861)
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	for _, f := range []stateport.RunFilter{{Since: day}, {Until: &day}, {Since: day, Until: new(day.Add(time.Hour))}} {
		f.Limit = 50
		for _, build := range []func(stateport.RunFilter) (string, []any){runListCandidateQuery, func(f stateport.RunFilter) (string, []any) {
			return runListAggregatePageQuery(stateport.RunListFilter{RunFilter: f}, 0, nil)
		}} {
			q, args := build(f)
			plan := boundQueryPlan(t, s, q, args)
			t.Log(plan)
			if strings.Contains(plan, "USING INDEX run_history") || strings.Contains(plan, "TEMP B-TREE FOR ORDER BY") {
				t.Error("candidate window reorders historical payload reads", plan)
			}
		}
	}
}

func TestRunListBroadRefKeepsFacetSeeks(t *testing.T) {
	for _, count := range []int{861, 8000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s := testStore(t)
			seedUncachedRunList(t, s, count)
			f := uncachedRunListFilters()[0].filter
			f.Ref = "refs/heads/main"
			for _, view := range []string{"all", "running", "held", "failed-today", "passed-today"} {
				for _, cursor := range []int64{0, 4000} {
					f.View = view
					q, args := runListAggregateQuery(f, cursor)
					frozen, frozenArgs := frozenRunListAggregateQuery(f, cursor)
					_, _, steps := holdSQLWork(t, s, q, args)
					_, _, baseline := holdSQLWork(t, s, frozen, frozenArgs)
					t.Logf("broad ref view=%s cursor=%d VM steps=%d baseline=%d", view, cursor, steps, baseline)
					if steps > baseline {
						t.Fatal("broad ref lost covering facet and distinct-value seeks", steps, baseline)
					}
				}
			}
		})
	}
}
