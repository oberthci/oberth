package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRepositoryScopeQueriesUseIndexes(t *testing.T) {
	s := testStore(t)
	for _, scope := range [][]string{{"origin"}, {"origin/team/repo"}, {"origin/team/repo", "other"}} {
		predicate, args := repositoryScopePredicate("canonical", "upstream", scope)
		plan := boundQueryPlan(t, s, `SELECT canonical FROM repositories WHERE `+predicate+` ORDER BY canonical`, args)
		if strings.Contains(plan, "SCAN repositories") || !strings.Contains(plan, "SEARCH repositories") {
			t.Fatal("repository scope scans catalogue", scope, plan)
		}
		predicate, args = scopedIssuePredicate(stateport.IssueScope{Upstreams: scope})
		plan = boundQueryPlan(t, s, `SELECT id FROM issues WHERE `+predicate, args)
		if strings.Contains(plan, "SCAN issues") || !strings.Contains(plan, "SEARCH issues") {
			t.Fatal("repository scope scans all issue history", scope, plan)
		}
	}
}
