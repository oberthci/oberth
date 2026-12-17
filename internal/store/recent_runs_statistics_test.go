package store

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRecentRunsPlanIndependentOfStatistics(t *testing.T) {
	s, repos := sizedListCostFixture(t, 1240)
	_, err := s.writer.ExecContext(t.Context(), "UPDATE runs SET ref='refs/heads/main'")
	requireOK(t, err)
	selection := map[string]stateport.RunHistory{}
	for _, repo := range repos {
		selection[repo] = stateport.RunHistory{Ref: "refs/heads/main", Through: 1240}
	}
	query, args := recentRunsQuery+" ORDER BY repositories.id,runs.sequence", []any{encode(selection), stateport.RecentRunLimit}
	before := boundQueryPlan(t, s, query, args)
	n, examined, steps := holdSQLWork(t, s, query, args)
	t.Logf("without statistics: returned=%d scans=%d VM steps=%d\n%s", n, examined, steps, before)
	want, err := s.RecentRuns(t.Context(), selection)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), "ANALYZE")
	requireOK(t, err)
	// ANALYZE loads statistics on its own connection. A fresh reader must
	// compile the second plan, as when an analyzed database is reopened.
	requireOK(t, s.readers.Close())
	s.readers = pool(s.path, "ro", s.options, 8)
	after := boundQueryPlan(t, s, query, args)
	n, examined, steps = holdSQLWork(t, s, query, args)
	t.Logf("with statistics: returned=%d scans=%d VM steps=%d\n%s", n, examined, steps, after)
	got, err := s.RecentRuns(t.Context(), selection)
	requireOK(t, err)
	if !reflect.DeepEqual(got, want) || len(got) != len(repos) {
		t.Fatal("statistics changed the selected history", got, want)
	}
	if examined != 0 || steps > 200*len(selection)*stateport.RecentRunLimit {
		t.Fatalf("repository history work is not bounded by the selection: scans=%d VM steps=%d", examined, steps)
	}
	if before != after {
		t.Fatalf("statistics changed the repository history plan:\nbefore:\n%s\nafter:\n%s", before, after)
	}
}
