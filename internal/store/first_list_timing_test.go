package store

import (
	"fmt"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Opt-in measurements exclude Open and never assert wall-clock windows on CI.
// Compare the first read with a cached repeat and a read after a commit.
func TestFirstListsAfterOpenTiming(t *testing.T) {
	if os.Getenv("FIRSTLIST_TIMING") == "" {
		t.Skip("opt-in first-read measurement")
	}
	t.Run("runs", measureFirstRunLists)
	t.Run("distinct runs", measureDistinctFirstRunLists)
	for _, analyzed := range []bool{false, true} {
		t.Run(fmt.Sprintf("recent/analyzed=%t", analyzed), func(t *testing.T) {
			s, repos := sizedListCostFixture(t, 1240)
			_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET ref='refs/heads/main'")
			requireOK(t, err)
			if analyzed {
				_, err = s.writer.ExecContext(t.Context(), "ANALYZE")
				requireOK(t, err)
			}
			selection := map[string]stateport.RunHistory{}
			for _, repo := range repos {
				selection[repo] = stateport.RunHistory{Ref: "refs/heads/main", Through: 1240}
			}
			measureFirstList(t, s, func(s *Store) {
				rows, err := s.RecentRuns(t.Context(), selection)
				requireOK(t, err)
				if len(rows) != len(repos) {
					t.Fatal("repository count", len(rows), len(repos))
				}
			})
		})
	}

	t.Run("issues", func(t *testing.T) {
		s := workspacePerformanceStore(t)
		measureFirstList(t, s, func(s *Store) {
			page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{State: "open", Limit: 50})
			requireOK(t, err)
			if len(page.Issues) != 50 || page.Total != 195 {
				t.Fatal("issue counts", len(page.Issues), page.Total)
			}
		})
	})
}

func measureFirstRunLists(t *testing.T) {
	t.Helper()
	s, repos := sizedListCostFixture(t, 1240)
	for _, limit := range []int{50, 100} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			measureFirstList(t, s, func(s *Store) {
				rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: limit, Repositories: repos})
				requireOK(t, err)
				if len(rows) != limit {
					t.Fatal("run count", len(rows), limit)
				}
			})
		})
	}
}

func measureDistinctFirstRunLists(t *testing.T) {
	for _, tags := range []int{80, 2400} {
		s, repos := sizedListCostFixture(t, 240)
		setDistinctRunExports(t, s, 100, tags)
		for _, limit := range []int{50, 100} {
			t.Run(fmt.Sprintf("tags=%d/limit=%d", tags, limit), func(t *testing.T) {
				measureFirstList(t, s, func(s *Store) {
					rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: limit, Repositories: repos})
					requireOK(t, err)
					checkDistinctExportRows(t, rows, limit)
				})
			})
		}
	}
}

func measureFirstList(t *testing.T, seed *Store, read func(*Store)) {
	t.Helper()
	path, options := seed.path, seed.options
	requireOK(t, seed.Close())
	var first, repeated, afterWrite []time.Duration
	for range 5 {
		s, err := Open(t.Context(), path, options)
		requireOK(t, err)
		start := time.Now() //nolint:forbidigo // Diagnostic timing with no wall-time assertions.
		read(s)
		first = append(first, time.Since(start)) //nolint:forbidigo // Measure the first list after Open.
		start = time.Now()                       //nolint:forbidigo // Measure the immediate repeat for comparison.
		read(s)
		repeated = append(repeated, time.Since(start)) //nolint:forbidigo // Report the repeated read separately.
		_, err = s.writer.ExecContext(t.Context(), `INSERT INTO authority_revision VALUES(1,1)
ON CONFLICT(singleton) DO UPDATE SET revision=revision+1`)
		requireOK(t, err)
		start = time.Now() //nolint:forbidigo // Keep the write out of the measured read.
		read(s)
		afterWrite = append(afterWrite, time.Since(start)) //nolint:forbidigo // Read after invalidating the page cache.
		requireOK(t, s.Close())
	}
	slices.Sort(first)
	slices.Sort(repeated)
	slices.Sort(afterWrite)
	t.Logf("first read after Open: median=%s max=%s samples=%v", first[2], first[4], first)
	t.Logf("repeated read: median=%s max=%s samples=%v", repeated[2], repeated[4], repeated)
	t.Logf("read after write: median=%s max=%s samples=%v", afterWrite[2], afterWrite[4], afterWrite)
}
