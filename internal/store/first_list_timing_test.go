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
// Every sample reopens the store: no page, row or issue-fact cache is warm.
func TestFirstListsAfterOpenTiming(t *testing.T) {
	if os.Getenv("FIRSTLIST_TIMING") == "" {
		t.Skip("opt-in first-read measurement")
	}
	t.Run("runs", measureFirstRunLists)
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

func measureFirstList(t *testing.T, seed *Store, read func(*Store)) {
	t.Helper()
	path, options := seed.path, seed.options
	requireOK(t, seed.Close())
	var samples []time.Duration
	for range 5 {
		s, err := Open(t.Context(), path, options)
		requireOK(t, err)
		start := time.Now() //nolint:forbidigo // Diagnostic timing with no wall-time assertions.
		read(s)
		samples = append(samples, time.Since(start)) //nolint:forbidigo // Record only the first list after Open.
		requireOK(t, s.Close())
	}
	slices.Sort(samples)
	t.Logf("first read after Open: median=%s max=%s samples=%v", samples[2], samples[4], samples)
}
