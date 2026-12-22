package store

import (
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// runDayCountQuery counts the day population in the same transaction as the
// existing facets. Active and terminal status sets are disjoint. Separate
// index seeks avoid scanning historical finishes through an OR predicate.
func runDayCountQuery(f stateport.RunListFilter) (string, []any) {
	predicate, scopeArgs := runPredicate(f.RunFilter)
	args := []any{}
	count := func(condition string) string {
		args = append(args, scopeArgs...)
		return `(SELECT count(*) FROM runs INDEXED BY run_list_facets WHERE runs.repo_id=repositories.id AND (` + predicate + `) AND (` + condition + `))`
	}
	active := count(facetActive)
	finished := count(`runs.status IN ('passed','failed','cancelled') AND ` + facetFinish + `>=?`)
	args = append(args, strings.TrimSuffix(f.TodaySince.UTC().Format(time.RFC3339Nano), "Z"))
	scope, repoArgs := scopePredicate("repositories.canonical", f.SelectedRepos)
	args = append(args, repoArgs...)
	return `SELECT coalesce(sum(` + active + `+` + finished + `),0) FROM repositories WHERE ` + scope, args
}
