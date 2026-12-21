package store

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunListSinceRowsBoundedFirstAndAfterCommit(t *testing.T) {
	for _, count := range []int{861, 8000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, repos := sizedListCostFixture(t, count-1)
			created := s.options.Clock().Add(-48 * time.Hour)
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed',steps_pending=0,steps_passed=step_count,
 summary=json_set(summary,'$.status','passed','$.created_at',?,'$.finished_at',?)`, created.Format(time.RFC3339Nano), created.Add(time.Hour).Format(time.RFC3339Nano))
			requireOK(t, err)
			meter := meterServerReaders(t, s)
			f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Since: created.Add(-time.Hour), Limit: 50}, TodaySince: s.options.Clock()}
			cutoff := s.options.Clock().Add(-time.Hour)
			held := func(stateport.Run) bool { return false }
			for _, phase := range []string{"first", "after_commit"} {
				if phase == "after_commit" {
					commitListNoise(t, s)
				}
				before := meter.returned.Load()
				got, err := s.ReadRunList(t.Context(), f, &cutoff, held)
				requireOK(t, err)
				read := meter.returned.Load() - before
				t.Logf("%s runs=%d returned=%d", phase, count, read)
				if read > int64(2*f.Limit+len(repos)+20) {
					t.Errorf("since read materialized historical candidates: %d rows", read)
				}
				want, err := s.ReadRunList(t.Context(), f, nil, held)
				requireOK(t, err)
				if encode(got) != encode(want) {
					t.Fatal("since aggregates changed the selector answer")
				}
				if len(s.runRows.values) != 0 {
					t.Fatal("since read churned the broad first-page row cache")
				}
			}
		})
	}
}

func TestRunListSinceViewsMatchSelector(t *testing.T) {
	s := testStore(t)
	seedUncachedRunList(t, s, 173)
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	cutoff := day.Add(23 * time.Hour)
	held := stateport.RunListHoldObserver(&cutoff, func(r stateport.Run) bool { return r.Sequence%3 == 0 })
	for _, since := range []time.Time{day.Add(-time.Hour), day, day.Add(24 * time.Hour), day.Add(48 * time.Hour)} {
		for _, view := range []string{"all", "running", "held", "failed-today", "passed-today"} {
			for _, newer := range []bool{false, true} {
				f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Since: since, Limit: 7, Before: 119, Newer: newer}, View: view, TodaySince: day}
				want, err := s.readRunList(t.Context(), runListRead{filter: f, observe: held})
				requireOK(t, err)
				got, err := s.readRunList(t.Context(), runListRead{filter: f, holdSince: &cutoff, observe: held})
				requireOK(t, err)
				if encode(got) != encode(want) {
					t.Fatalf("since=%s view=%s newer=%t changed selector answer", since, view, newer)
				}
			}
		}
	}
}

func TestRunListSinceNamesUseCoveringIndex(t *testing.T) {
	s := testStore(t)
	f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Since: s.options.Clock().Add(-time.Hour), Limit: 50}}
	for _, tc := range []struct{ column, index string }{{facetActor, "run_list_agents"}, {"runs.patch_actors", "run_patch_actors"}} {
		q, args := runListFacetNamesQuery(f, tc.column, tc.index, false)
		plan := boundQueryPlan(t, s, "SELECT "+q+" FROM repositories", args)
		t.Log(plan)
		if !strings.Contains(plan, "INDEX run_list_facets") {
			t.Fatal("since names lost the compact index", plan)
		}
		assertRunNamesIndexOnly(t, s, "SELECT "+q+" FROM repositories", args)
	}
}

// SQLite can report INDEX for expression indexes that perform no table reads.
// Check the actual bytecode rather than relying on that display annotation.
func assertRunNamesIndexOnly(t *testing.T, s *Store, q string, args []any) {
	t.Helper()
	var root int
	requireOK(t, s.readers.QueryRowContext(t.Context(), "SELECT rootpage FROM sqlite_schema WHERE name='runs'").Scan(&root))
	rows, err := s.readers.QueryContext(t.Context(), "EXPLAIN "+q, args...)
	requireOK(t, err)
	defer rows.Close()
	cursors := map[int]bool{}
	for rows.Next() {
		var addr, p1, p2, p3, p5 int
		var opcode string
		var p4, comment sql.NullString
		requireOK(t, rows.Scan(&addr, &opcode, &p1, &p2, &p3, &p4, &p5, &comment))
		if opcode == "OpenRead" && p2 == root && p3 == 0 {
			cursors[p1] = true
		}
		if opcode == "Column" && cursors[p1] {
			t.Fatalf("since names read raw runs column %d", p2)
		}
	}
	requireOK(t, rows.Err())
}
