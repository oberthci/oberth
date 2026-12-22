package store

import (
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func groupListCostStore(t *testing.T) (*Store, []string) {
	t.Helper()
	s := testStore(t)
	body, err := os.ReadFile("testdata/list-cost-group.sql")
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), string(body))
	requireOK(t, err)
	for table, want := range map[string]int{"repositories": 19, "runs": 861, "publications": 1180, "promotions": 321, "issues": 2113} {
		var got int
		requireOK(t, s.writer.QueryRowContext(t.Context(), "SELECT count(*) FROM "+table).Scan(&got))
		if got != want {
			t.Fatalf("fixture %s=%d, want %d", table, got, want)
		}
	}
	repos := []string{}
	for i := 1; i <= 19; i++ {
		repos = append(repos, fmt.Sprintf("origin/team/cost-%02d", i))
	}
	return s, repos
}

func TestGroupedRepositoryListCostAfterCommit(t *testing.T) {
	s, repos := groupListCostStore(t)
	meter := meterServerReaders(t, s)
	filter := stateport.RunFilter{Repositories: repos, Ref: "refs/heads/main", CurrentRefs: true, LatestRepository: true, Limit: 100}
	want, err := s.Runs(t.Context(), filter)
	requireOK(t, err)
	if len(want) != 19 {
		t.Fatal("repository fixture", len(want))
	}
	for range 2 {
		_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`)
		requireOK(t, err)
		before := meter.decoded.Load()
		got, err := s.Runs(t.Context(), filter)
		requireOK(t, err)
		if encode(got) != encode(want) {
			t.Fatal("committed noise changed grouped answer")
		}
		// Branch panels project only their winners after a commit; no retained
		// row setup is needed on their first read. The generation cache keeps warm reads.
		if n := meter.decoded.Load() - before; n != int64(len(want)) {
			t.Fatalf("grouped read projected %d rows, want %d winners", n, len(want))
		}
		before = meter.decoded.Load()
		_, err = s.Runs(t.Context(), filter)
		requireOK(t, err)
		if n := meter.decoded.Load() - before; n != 0 {
			t.Fatalf("warm grouped read repeated %d projections", n)
		}
	}
}

func TestFailedListCostsAcrossCommit(t *testing.T) {
	for _, count := range []int{861, 8000} {
		s := testStore(t)
		seedUncachedRunList(t, s, count)
		meter := meterServerReaders(t, s)
		f := uncachedRunListFilters()[0].filter
		f.Status = "failed"
		cutoff := time.Date(2026, 11, 16, 23, 0, 0, 0, time.UTC)
		for round := range 2 {
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`)
			requireOK(t, err)
			before := meter.returned.Load()
			projections := meter.decoded.Load()
			want, err := s.ReadRunList(t.Context(), f, &cutoff, uncachedListHeld)
			requireOK(t, err)
			n := meter.returned.Load() - before
			t.Logf("history=%d round=%d after commit rows=%d projections=%d", count, round, n, meter.decoded.Load()-projections)
			if n > 2*int64(f.Limit)+20 {
				t.Errorf("after commit: %d rows at history %d", n, count)
			}
			if round > 0 && meter.decoded.Load() != projections {
				t.Errorf("unchanged failed page repeated %d projections", meter.decoded.Load()-projections)
			}
			before = meter.returned.Load()
			got, err := s.ReadRunList(t.Context(), f, &cutoff, uncachedListHeld)
			requireOK(t, err)
			if encode(got) != encode(want) {
				t.Fatal("cached aggregate changed answer")
			}
			t.Logf("history=%d cached rows=%d", count, meter.returned.Load()-before)
			if n := meter.returned.Load() - before; n > 3 {
				t.Errorf("cached failed list: %d rows at history %d", n, count)
			}
		}
	}
}

func TestGroupClosedIssueCost(t *testing.T) {
	s, _ := groupListCostStore(t)
	meter := meterServerReaders(t, s)
	for range 2 {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET revision=revision+1 WHERE sequence=1`)
		requireOK(t, err)
		before := meter.returned.Load()
		queries := meter.queries.Load()
		page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "closed", Limit: 50})
		requireOK(t, err)
		if len(page.Issues) != 50 {
			t.Fatal("closed fixture", len(page.Issues))
		}
		if n := meter.queries.Load() - queries; n > 8 {
			t.Fatalf("closed page used %d queries", n)
		}
		if n := meter.returned.Load() - before; n > 2220 {
			t.Fatalf("closed page read %d rows", n)
		}
	}
}
