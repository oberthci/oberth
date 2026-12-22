package store

import (
	"database/sql"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// Frozen 802aae8f aggregate query; independent of the production index choice.
func frozenRunListAggregateQuery(f stateport.RunListFilter, cursor int64) (string, []any) {
	predicate, scopeArgs := runPredicate(f.RunFilter)
	args := []any{}
	subquery := func(columns, condition string) string {
		args = append(args, scopeArgs...)
		return `(SELECT ` + columns + ` FROM runs INDEXED BY run_list_facets WHERE runs.repo_id=repositories.id AND (` + predicate + `) AND (` + condition + `))`
	}
	plain := f.RunFilter
	plain.Repositories, plain.Limit, plain.Before, plain.Cursor, plain.Newer = nil, 0, 0, "", false
	all := "repositories.run_count"
	if !reflect.DeepEqual(plain, stateport.RunFilter{}) {
		all = subquery("count(*)", "1")
	}
	running := subquery("count(*)", facetActive)
	failed := subquery("count(*)", facetToday(f, "failed"))
	passed := subquery("count(*)", facetToday(f, "passed"))
	selected := "all_runs"
	switch f.View {
	case "running":
		selected = "running"
	case "held":
		selected = "0"
	case "failed-today":
		selected = "failed"
	case "passed-today":
		selected = "passed"
	}
	offset := "0"
	if cursor > 0 || f.Newer {
		comparison := "runs.sequence>=?"
		if f.Newer {
			comparison = "runs.sequence>?"
		}
		offset = subquery("count(*)", "("+facetView(f)+") AND "+comparison)
		args = append(args, cursor)
	}
	// Seek the next distinct key instead of visiting every historical actor.
	// This also avoids SQLite recomputing an indexed JSON expression inside DISTINCT aggregates.
	distinct := func(column, index string) string {
		args = append(args, scopeArgs...)
		args = append(args, scopeArgs...)
		return `(WITH RECURSIVE names(value) AS (
   SELECT min(` + column + `) FROM runs INDEXED BY ` + index + ` WHERE runs.repo_id=repositories.id AND (` + predicate + `)
   UNION ALL SELECT (SELECT min(` + column + `) FROM runs INDEXED BY ` + index + ` WHERE runs.repo_id=repositories.id AND (` + predicate + `) AND ` + column + `>names.value) FROM names WHERE value IS NOT NULL)
   SELECT json_group_array(value) FROM names WHERE value IS NOT NULL)`
	}
	actors := distinct(facetActor, "run_list_agents")
	patches := distinct("runs.patch_actors", "run_patch_actors")
	scope, repoArgs := scopePredicate("repositories.canonical", f.Repositories)
	args = append(args, repoArgs...)
	query := `WITH facts AS MATERIALIZED (SELECT repositories.canonical,` + all + ` AS all_runs,` + running + ` AS running,` + failed + ` AS failed,` + passed + ` AS passed,` + offset + ` AS offset,` + actors + ` AS actors,` + patches + ` AS patches FROM repositories WHERE ` + scope + `)
 SELECT canonical,all_runs,running,failed,passed,` + selected + `,offset,actors,patches FROM facts WHERE all_runs>0`
	return query, args
}

func TestRunListFilteredQueriesMatchFrozenSQL(t *testing.T) {
	s, _ := listDifferentialFixture(t)
	now := s.options.Clock()
	for _, ref := range []string{"", "refs/heads/main", "refs/heads/topic", "refs/tags/v1", "refs/heads/absent"} {
		for _, scope := range [][]string{nil, {}, {"origin/team/repo"}, {"origin/team/second", "origin/team/private"}} {
			for _, selector := range listDifferentialSelectors(now) {
				f := stateport.RunListFilter{RunFilter: selector, TodaySince: now.Add(-time.Hour)}
				f.Ref, f.Repositories, f.Limit = ref, scope, 7
				for _, view := range []string{"all", "running", "held", "failed-today", "passed-today"} {
					f.View = view
					q, args := runListAggregateQuery(f, 25)
					frozen, frozenArgs := frozenRunListAggregateQuery(f, 25)
					got, want := runListSQLBytes(t, s, q, args), runListSQLBytes(t, s, frozen, frozenArgs)
					slices.Sort(got)
					slices.Sort(want)
					if encode(got) != encode(want) {
						t.Fatalf("aggregate bytes changed for %+v: %s != %s", f, encode(got), encode(want))
					}
				}
				q, args := runListCandidateQuery(f.RunFilter)
				predicate, oldArgs := runPredicate(f.RunFilter)
				source, sourceArgs := runReadSource(f.RunFilter)
				// Keep the frozen stored bytes/source. Patched is derived from the decoded
				// actor array now; TestRunListPatchedFactsMatchSQL pins that removed SQL column.
				frozen := `SELECT runs.sequence,runs.revision,runs.summary,runs.origin,runs.patch_actors FROM ` + source + ` WHERE ` + predicate + ` ORDER BY runs.sequence DESC`
				got, want := runListSQLBytes(t, s, q, args), runListSQLBytes(t, s, frozen, append(sourceArgs, oldArgs...))
				if encode(got) != encode(want) {
					t.Fatalf("candidate bytes changed for %+v: %s != %s", f, encode(got), encode(want))
				}
			}
		}
	}
}

func runListSQLBytes(t *testing.T, s *Store, q string, args []any) []string {
	t.Helper()
	rows, err := s.readers.QueryContext(t.Context(), q, args...)
	requireOK(t, err)
	defer rows.Close()
	columns, err := rows.Columns()
	requireOK(t, err)
	result := []string{}
	for rows.Next() {
		fields := make([]sql.RawBytes, len(columns))
		dest := make([]any, len(fields))
		for i := range fields {
			dest[i] = &fields[i]
		}
		requireOK(t, rows.Scan(dest...))
		result = append(result, encode(fields))
	}
	requireOK(t, rows.Err())
	return result
}

func TestRunListComplexRefKeepsFrozenSQL(t *testing.T) {
	now := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	for _, selector := range []stateport.RunFilter{
		{Status: "failed"}, {Actor: "worker"}, {Active: true}, {SkipResumed: true},
		{RefGlob: "refs/heads/*"}, {Since: now}, {Until: &now}, {Latest: true},
		{CurrentRefs: true}, {Query: "build"}, {AfterSequence: 10},
	} {
		selector.Ref, selector.Limit = "refs/heads/main", 50
		f := stateport.RunListFilter{RunFilter: selector, TodaySince: now}
		q, args := runListAggregateQuery(f, 25)
		frozen, frozenArgs := frozenRunListAggregateQuery(f, 25)
		if q != frozen || encode(args) != encode(frozenArgs) {
			t.Fatalf("complex ref query changed for %+v", selector)
		}
	}
}
