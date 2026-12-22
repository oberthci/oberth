package store

import (
	"os"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func singleRepositoryListCostStore(t *testing.T) *Store {
	t.Helper()
	s := testStore(t)
	body, err := os.ReadFile("testdata/list-cost.sql")
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), string(body))
	requireOK(t, err)
	return s
}

func TestListReadsSingleRepositoryCost(t *testing.T) {
	for _, name := range []string{"repository_after_commit", "run_after_commit", "failed_cached", "closed_after_commit"} {
		t.Run(name, func(t *testing.T) {
			s := singleRepositoryListCostStore(t)
			if name == "closed_after_commit" {
				_, err := s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed)
 SELECT id,json_object('owner','worker','acquired_at','2026-11-01T00:00:00Z',
 'expires_at','2026-11-01T01:00:00Z','ended_at','2026-11-01T00:30:00Z'),1,0 FROM issues WHERE id>150`)
				requireOK(t, err)
			}
			meter := meterServerReaders(t, s)
			want := encode(readSingleRepositoryList(t, s, name))
			for range 2 {
				if name != "failed_cached" {
					_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`)
					requireOK(t, err)
				}
				queries, rows, projections := meter.queries.Load(), meter.returned.Load(), meter.decoded.Load()
				if got := encode(readSingleRepositoryList(t, s, name)); got != want {
					t.Fatal("committed noise changed the list answer")
				}
				checkSingleRepositoryListCost(t, name, [3]int64{meter.queries.Load() - queries, meter.returned.Load() - rows, meter.decoded.Load() - projections})
			}
		})
	}
}

func readSingleRepositoryList(t *testing.T, s *Store, name string) any {
	t.Helper()
	var value any
	var err error
	switch name {
	case "repository_after_commit":
		value, err = s.Runs(t.Context(), stateport.RunFilter{Repositories: []string{"origin/team/repo"}, Ref: "refs/heads/main", CurrentRefs: true, LatestRepository: true, Limit: 100})
	case "run_after_commit", "failed_cached":
		filter := stateport.RunListFilter{RunFilter: stateport.RunFilter{Repositories: []string{"origin/team/repo"}, Limit: 50}}
		if name == "failed_cached" {
			filter.Status = "failed"
		}
		cutoff := time.Date(2026, 11, 16, 11, 0, 0, 0, time.UTC)
		value, err = s.ReadRunList(t.Context(), filter, &cutoff, func(stateport.Run) bool { return false })
	case "closed_after_commit":
		value, err = s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "closed", Limit: 50})
	default:
		t.Fatal("unknown read", name)
	}
	requireOK(t, err)
	return value
}

func checkSingleRepositoryListCost(t *testing.T, name string, work [3]int64) {
	t.Helper()
	queries, rows, projections := work[0], work[1], work[2]
	t.Logf("queries=%d returned=%d history projection rows=%d", queries, rows, projections)
	switch name {
	case "repository_after_commit":
		// Branch panels project their bounded winners after a write; the first
		// read does not pay for retained row setup.
		if projections != 1 {
			t.Errorf("repository page projected %d rows, want one winner", projections)
		}
	case "run_after_commit":
		if projections != 0 {
			t.Errorf("unchanged page repeated %d history projection rows", projections)
		}
	case "failed_cached":
		if rows > 3 {
			t.Errorf("cached failed list read %d rows, want only generation observations", rows)
		}
	case "closed_after_commit":
		if rows > 360 {
			t.Errorf("closed page repeated historical lease rows: %d rows", rows)
		}
		if queries > 8 {
			t.Errorf("closed page used %d queries, want a bounded page read", queries)
		}
	}
}
