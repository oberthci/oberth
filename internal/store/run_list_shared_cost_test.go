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

func TestRepositoryDistinctPlansProjectionWork(t *testing.T) {
	var sharedSteps int
	for _, distinct := range []bool{false, true} {
		s, repos := groupListCostStore(t)
		if distinct {
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan.entries[110].name',printf('test %03d',500+repo_id))`)
			requireOK(t, err)
		}
		page, args := runListSelection(repositoryListCostFilter(repos), 0)
		rows, _, steps := holdSQLWork(t, s, runRepositoryHistoryQuery(page, true), args)
		t.Logf("distinct=%t rows=%d steps=%d", distinct, rows, steps)
		if !distinct {
			sharedSteps = steps
		}
		if rows != 19 || steps > 28000 || steps != sharedSteps {
			t.Errorf("repository projection distinct=%t: rows=%d steps=%d", distinct, rows, steps)
		}
	}
}
