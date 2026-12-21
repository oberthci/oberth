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
			meter := meterServerReaders(t, s)
			cutoff := time.Date(2026, 11, 16, 11, 0, 0, 0, time.UTC)
			read := func() string {
				t.Helper()
				var value any
				switch name {
				case "repository_after_commit":
					rows, e := s.Runs(t.Context(), stateport.RunFilter{Repositories: []string{"origin/team/repo"}, Ref: "refs/heads/main", CurrentRefs: true, LatestRepository: true, Limit: 100})
					requireOK(t, e)
					value = rows
				case "run_after_commit", "failed_cached":
					f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Repositories: []string{"origin/team/repo"}, Limit: 50}}
					if name == "failed_cached" {
						f.Status = "failed"
					}
					rows, e := s.ReadRunList(t.Context(), f, &cutoff, func(stateport.Run) bool { return false })
					requireOK(t, e)
					value = rows
				case "closed_after_commit":
					rows, e := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "closed", Limit: 50})
					requireOK(t, e)
					value = rows
				}
				return encode(value)
			}
			want := read()
			for range 2 {
				if name != "failed_cached" {
					_, e := s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`)
					requireOK(t, e)
				}
				beforeQ, beforeRows, beforeDecoded := meter.queries.Load(), meter.returned.Load(), meter.decoded.Load()
				if got := read(); got != want {
					t.Fatal("committed noise changed the list answer")
				}
				t.Logf("queries=%d returned=%d decoded=%d", meter.queries.Load()-beforeQ, meter.returned.Load()-beforeRows, meter.decoded.Load()-beforeDecoded)
				switch name {
				case "repository_after_commit", "run_after_commit":
					if decoded := meter.decoded.Load() - beforeDecoded; decoded != 0 {
						t.Errorf("unchanged page repeated %d history projections", decoded)
					}
				case "failed_cached":
					if rows := meter.returned.Load() - beforeRows; rows > 3 {
						t.Errorf("cached failed list read %d rows, want only generation observations", rows)
					}
				case "closed_after_commit":
					if queries := meter.queries.Load() - beforeQ; queries > 8 {
						t.Errorf("closed page used %d queries, want a bounded page read", queries)
					}
				}

			}
		})
	}
}
