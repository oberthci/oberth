package store

import (
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
)

func TestRunListAggregateScopeWork(t *testing.T) {
	s, repos := groupListCostStore(t)
	f := stateport.RunListFilter{RunFilter: stateport.RunFilter{Repositories: repos, Limit: 50}, View: "held"}
	q, args := runListAggregateQuery(f, 0)
	rows, _, steps := holdSQLWork(t, s, q, args)
	t.Logf("rows=%d native steps=%d", rows, steps)
	if rows != len(repos) || steps > 18000 {
		t.Fatalf("scoped aggregate: rows=%d steps=%d", rows, steps)
	}
}

func TestRunListSharesPagePlanWork(t *testing.T) {
	s, _ := sizedListCostFixture(t, 240)
	page, args := runListSelection(stateport.RunFilter{Limit: 100}, 0)
	rows, _, steps := holdSQLWork(t, s, runHistoryInputQuery(page), args)
	t.Logf("rows=%d native steps=%d", rows, steps)
	if rows != 100 || steps > 30000 {
		t.Fatalf("repeated page plan: rows=%d steps=%d", rows, steps)
	}
}
