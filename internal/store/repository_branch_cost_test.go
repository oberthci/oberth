package store

import (
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositoryBranchSelectionReadsBoundedHistory(t *testing.T) {
	for _, count := range []int{861, 8000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			s, repos := repositoryListCostFixture(t, count)
			commitListNoise(t, s)
			f := repositoryListCostFilter(repos)
			visited := checkRepositoryBranchCost(t, s, f)
			if visited != 0 {
				t.Fatal("read deliveries older than the direct result", visited)
			}
			_, err := s.writer.ExecContext(t.Context(), "ANALYZE")
			requireOK(t, err)
			checkRepositoryBranchCost(t, s, f)
			if count == 861 {
				q, args := runListSelection(f, 0)
				removed, restored := repositoryBranchIndexRemoval(t, s, q, args)
				if removed <= int64(2*len(repos)) || restored != visited {
					t.Fatal("index removal/restoration did not change measured work", removed, restored, visited)
				}
				t.Logf("index removal control: delivery visits=%d; restored=%d", removed, restored)
			}
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.created_at','2026-11-16T10:30:00Z')
 WHERE sequence>(SELECT max(sequence)-19 FROM runs)`)
			requireOK(t, err)
			checkRepositoryBranchCost(t, s, f)
		})
	}
}

func checkRepositoryBranchCost(t *testing.T, s *Store, f stateport.RunFilter) int64 {
	t.Helper()
	q, args := runListSelection(f, 0)
	rows, scans, steps := holdSQLWork(t, s, q, args)
	// The visitor is non-deterministic and returns true. Native counters above
	// use the unmodified query as an independent check of discarded join work.
	observed := strings.Replace(q, "WHERE d.status=", "WHERE oberth_test_holdsql_visit(d.rowid) AND d.status=", 1)
	holdSQLVisits.Store(0)
	got, _, _ := holdSQLWork(t, s, observed, args)
	visited := holdSQLVisits.Load()
	t.Logf("selected=%d delivery rows visited=%d fullscan=%d VM steps=%d", rows, visited, scans, steps)
	if rows != len(f.Repositories) || got != rows {
		t.Fatal("incomplete selection", rows, got)
	}
	if visited > int64(2*len(f.Repositories)) || steps > 10000 {
		t.Fatal("repository selection reads historical deliveries", visited, steps)
	}
	return visited
}

func repositoryBranchIndexRemoval(t *testing.T, s *Store, q string, args []any) (removed, restored int64) {
	t.Helper()
	observed := strings.Replace(q, "WHERE d.status=", "WHERE oberth_test_holdsql_visit(d.rowid) AND d.status=", 1)
	_, err := s.writer.ExecContext(t.Context(), "DROP INDEX publication_branch_delivery")
	requireOK(t, err)
	holdSQLVisits.Store(0)
	holdSQLWork(t, s, observed, args)
	removed = holdSQLVisits.Load()
	_, err = s.writer.ExecContext(t.Context(), publicationBranchSchema)
	requireOK(t, err)
	holdSQLVisits.Store(0)
	holdSQLWork(t, s, observed, args)
	return removed, holdSQLVisits.Load()
}
