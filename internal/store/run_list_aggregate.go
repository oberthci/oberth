package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

const facetActor = `json_extract(runs.origin,'$.actor')`
const facetFinish = `rtrim(json_extract(runs.summary,'$.finished_at'),'Z')`
const facetActive = `runs.status IN ('queued','running')`

func facetToday(f stateport.RunListFilter, status string) string {
	if f.TodaySince.IsZero() {
		return "0"
	}
	qualifier := ""
	if status == "passed" {
		qualifier = ` AND coalesce(json_extract(runs.summary,'$.schedule_skipped'),0)=0`
	}
	// The formatted UTC timestamp contains no SQL metacharacters.
	return `(runs.status='` + status + `' AND ` + facetFinish + `>='` + strings.TrimSuffix(f.TodaySince.UTC().Format(time.RFC3339Nano), "Z") + `'` + qualifier + `)`
}

func facetView(f stateport.RunListFilter) string {
	switch f.View {
	case "running":
		return facetActive
	case "held":
		return "0"
	case "failed-today":
		return facetToday(f, "failed")
	case "passed-today":
		return facetToday(f, "passed")
	default:
		return "1"
	}
}

// Covering aggregates return one row per repository. Only the live observation
// window and the selected page leave SQLite as individual run records.
func runListAggregateQuery(f stateport.RunListFilter, cursor int64) (string, []any) {
	// The outer repository selection already enforces scope. Rebuilding the
	// same IN set in every correlated count/name seek repeats native work.
	content := f.RunFilter
	content.Repositories = nil
	predicate, scopeArgs := runPredicate(content)
	args := []any{}
	subquery := func(columns, condition, index string) string {
		args = append(args, scopeArgs...)
		return `(SELECT ` + columns + ` FROM runs INDEXED BY ` + index + ` WHERE runs.repo_id=repositories.id AND (` + predicate + `) AND (` + condition + `))`
	}
	plain := runListContentFilter(f.RunFilter)
	refOnly := plain
	refOnly.Ref = ""
	refSeek := f.Ref != "" && reflect.DeepEqual(refOnly, stateport.RunFilter{})
	all, index := "repositories.run_count", "run_list_facets"
	if refSeek {
		index = "run_ref"
	}
	if !reflect.DeepEqual(plain, stateport.RunFilter{}) {
		all = subquery("count(*)", "1", index)
	}
	running := subquery("count(*)", facetActive, "run_list_facets")
	failed := subquery("count(*)", facetToday(f, "failed"), "run_list_facets")
	passed := subquery("count(*)", facetToday(f, "passed"), "run_list_facets")
	selected := facetSelectedCount(f.View)
	offset := "0"
	if cursor > 0 || f.Newer {
		comparison := "runs.sequence>=?"
		if f.Newer {
			comparison = "runs.sequence>?"
		}
		offsetIndex := index
		if selected != "all_runs" {
			offsetIndex = "run_list_facets"
		}
		offset = subquery("count(*)", "("+facetView(f)+") AND "+comparison, offsetIndex)
		args = append(args, cursor)
	}
	scope, repoArgs := scopePredicate("repositories.canonical", f.Repositories)
	if refSeek {
		args = append(args, repoArgs...)
	}
	names := f
	names.Repositories = nil
	actors, actorArgs := runListFacetNamesQuery(names, facetActor, "run_list_agents", refSeek)
	patches, patchArgs := runListFacetNamesQuery(names, "runs.patch_actors", "run_patch_actors", refSeek)
	args = append(args, actorArgs...)
	args = append(args, patchArgs...)
	counts := all + ` AS all_runs,` + running + ` AS running,` + failed + ` AS failed,` + passed + ` AS passed,` + offset + ` AS offset`
	if refSeek {
		// Reuse the matching count to bound ref scans. Broad refs retain distinct
		// index seeks, and repositories without matches do not read names at all.
		query := `WITH facts AS MATERIALIZED (SELECT repositories.id,repositories.canonical,` + counts + ` FROM repositories WHERE ` + scope + `)
 SELECT canonical,all_runs,running,failed,passed,` + selected + `,offset,` + actors + `,` + patches + ` FROM facts AS repositories WHERE all_runs>0`
		return query, args
	}
	args = append(args, repoArgs...)
	query := `WITH facts AS MATERIALIZED (SELECT repositories.canonical,` + counts + `,` + actors + ` AS actors,` + patches + ` AS patches FROM repositories WHERE ` + scope + `)
 SELECT canonical,all_runs,running,failed,passed,` + selected + `,offset,actors,patches FROM facts WHERE all_runs>0`
	return query, args
}

// Classification ignores scope and paging; the SQL predicates keep both.
func runListContentFilter(f stateport.RunFilter) stateport.RunFilter {
	f.Repositories, f.Limit, f.Before, f.Cursor, f.Newer = nil, 0, 0, "", false
	return f
}

func onlyRunListSince(f stateport.RunFilter) bool {
	if f.Since.IsZero() {
		return false
	}
	content := runListContentFilter(f)
	content.Since = time.Time{}
	return reflect.DeepEqual(content, stateport.RunFilter{})
}

func facetSelectedCount(view string) string {
	switch view {
	case "running":
		return "running"
	case "held":
		return "0"
	case "failed-today":
		return "failed"
	case "passed-today":
		return "passed"
	default:
		return "all_runs"
	}
}

func runListFacetNamesQuery(f stateport.RunListFilter, column, index string, refSeek bool) (string, []any) {
	content := runListContentFilter(f.RunFilter)
	content.Status = ""
	statusOnly := f.Status != "" && reflect.DeepEqual(content, stateport.RunFilter{})
	if onlyRunListSince(f.RunFilter) || statusOnly {
		predicate, args := runPredicate(f.RunFilter)
		// The covering index supplies date/status filters and names in one pass;
		// an actor-index MIN would revisit raw historical rows for these filters.
		// Materialization also prevents DISTINCT from re-evaluating the indexed
		// actor expression against raw origin JSON.
		query := `(WITH names AS MATERIALIZED (SELECT ` + column + ` AS value
 FROM runs INDEXED BY run_list_facets WHERE runs.repo_id=repositories.id AND (` + predicate + `))
 SELECT json_group_array(value) FROM (SELECT DISTINCT value FROM names WHERE value IS NOT NULL ORDER BY value))`
		return query, args
	}
	broad, args := runListNamesQuery(f.RunFilter, column, index)
	if !refSeek {
		return broad, args
	}
	sparse, sparseArgs := runListNamesQuery(f.RunFilter, column, "run_ref")
	params := append([]any{f.Limit}, sparseArgs...)
	return `CASE WHEN all_runs<=? THEN ` + sparse + ` ELSE ` + broad + ` END`, append(params, args...)
}

// Seek the next distinct key instead of visiting every historical actor.
func runListNamesQuery(f stateport.RunFilter, column, index string) (string, []any) {
	predicate, scopeArgs := runPredicate(f)
	args := append(append([]any{}, scopeArgs...), scopeArgs...)
	if reflect.DeepEqual(runListContentFilter(f), stateport.RunFilter{}) {
		// An ordered point seek avoids the MIN aggregate's setup per name.
		first := `SELECT ` + column + ` FROM runs INDEXED BY ` + index + ` WHERE runs.repo_id=repositories.id AND (` + predicate + `)`
		order := ` ORDER BY ` + column + ` LIMIT 1`
		query := `(WITH RECURSIVE names(value) AS (
   SELECT (` + first + ` AND ` + column + ` IS NOT NULL` + order + `)
   UNION ALL SELECT (` + first + ` AND ` + column + `>names.value` + order + `) FROM names WHERE value IS NOT NULL)
   SELECT json_group_array(value) FROM names WHERE value IS NOT NULL)`
		return query, args
	}
	query := `(WITH RECURSIVE names(value) AS (
   SELECT min(` + column + `) FROM runs INDEXED BY ` + index + ` WHERE runs.repo_id=repositories.id AND (` + predicate + `)
   UNION ALL SELECT (SELECT min(` + column + `) FROM runs INDEXED BY ` + index + ` WHERE runs.repo_id=repositories.id AND (` + predicate + `) AND ` + column + `>names.value) FROM names WHERE value IS NOT NULL)
   SELECT json_group_array(value) FROM names WHERE value IS NOT NULL)`
	return query, args
}

func readRunListAggregates(ctx context.Context, tx *sql.Tx, f stateport.RunListFilter, cursor int64) (stateport.RunListPage, error) {
	_, page := f.SelectRunList(nil, 0, nil, nil)
	query, args := runListAggregateQuery(f, cursor)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return page, databaseError(err)
	}
	defer rows.Close()
	repos, agents := map[string]bool{}, map[string]bool{}
	for rows.Next() {
		var repo, actorJSON, patchJSON string
		var all, running, failed, passed, selected, offset int
		if err := rows.Scan(&repo, &all, &running, &failed, &passed, &selected, &offset, &actorJSON, &patchJSON); err != nil {
			return page, databaseError(err)
		}
		repos[repo] = true
		if err := addFacetAgents(agents, actorJSON, patchJSON); err != nil {
			return page, err
		}
		if selected > 0 {
			page.Counts.Repositories[repo] = selected
		}
		if f.SelectedRepos == nil || slices.Contains(f.SelectedRepos, repo) {
			page.Counts.Views["all"] += all
			page.Counts.Views["running"] += running
			if !f.TodaySince.IsZero() {
				page.Counts.Views["failed-today"] += failed
				page.Counts.Views["passed-today"] += passed
			}
			page.Total += selected
			page.Offset += offset
		}
	}
	page.Suggestions = stateport.RunListSuggestions{Repos: append([]string{}, slices.Sorted(maps.Keys(repos))...), Agents: append([]string{}, slices.Sorted(maps.Keys(agents))...)}
	return page, databaseError(rows.Err())
}

func (s *Store) aggregateRunList(ctx context.Context, tx *sql.Tx, read runListRead) (stateport.RunListPage, error) {
	f := read.filter
	facts, err := s.aggregateRunFacts(ctx, tx, read)
	page := facts.page
	if err != nil {
		return page, err
	}
	live := f.RunFilter
	live.HoldCandidatesOnly, live.HoldFinishedSince = true, read.holdSince
	candidates, err := s.runListCandidates(ctx, tx, live, read.generation)
	if err != nil {
		return page, err
	}

	sequences := []int64{}
	cursor := int64(0)
	if f.View == "held" {
		cursor = read.cursor
	}
	selected, _ := f.SelectRunList(candidates, cursor, nil, func(r stateport.Run) bool {
		if !read.observe(r) {
			return false
		}
		sequences = append(sequences, r.Sequence)
		applyFacetHold(&page, read, r)
		return true
	})
	if f.Newer {
		page.Offset = max(0, page.Offset-f.Limit)
	}
	selection := facts.selection
	if f.View == "held" {
		// The same snapshot's candidates already supplied the held page.
		selection = heldRunSelection(selected, candidates)
	}
	return s.readAggregateRunPage(ctx, tx, read, aggregateRunPage{sequences: sequences, page: page, selection: selection})
}

func runListAggregatePageQuery(f stateport.RunListFilter, cursor int64, held []int64) (string, []any) {
	predicate, args := runPredicate(f.RunFilter)
	source, sourceArgs := runListReadSource(f.RunFilter)
	args = append(sourceArgs, args...)
	scope, scopeArgs := scopePredicate("repositories.canonical", f.SelectedRepos)
	predicate += " AND " + scope
	args = append(args, scopeArgs...)
	view := facetView(f)
	if f.View == "held" || f.View == "running" {
		membership := "runs.sequence IN (SELECT value FROM json_each(?))"
		if f.View == "running" {
			view = "(" + view + ") AND NOT (" + membership + ")"
		} else {
			view = membership
		}
		args = append(args, encode(held))
	}
	query := `SELECT runs.sequence,json_array_length(runs.patch_actors)>0 FROM ` + source + ` WHERE ` + predicate + ` AND (` + view + `)`
	filter := f.RunFilter
	filter.Before = cursor
	return runPageQuery(query, args, filter, "runs.sequence")
}

type aggregateRunPage struct {
	sequences []int64
	page      stateport.RunListPage
	selection *aggregateRunSelection
}

func (s *Store) readAggregateRunPage(ctx context.Context, tx *sql.Tx, read runListRead, result aggregateRunPage) (stateport.RunListPage, error) {
	f, page := read.filter, result.page
	selection := result.selection
	var err error
	if selection == nil {
		value, e := readAggregateRunSelection(ctx, tx, read, result.sequences)
		if e != nil {
			return page, e
		}
		selection = &value
	}
	sequences, patched := selection.sequences, selection.patched
	if len(sequences) == 0 {
		return page, nil
	}
	page.Runs, err = s.runListRows(ctx, tx, listRunSelection(f, sequences), read.generation)
	for i := range page.Runs {
		page.Runs[i].Patched = patched[page.Runs[i].Sequence] || page.Runs[i].Origin.Resumed()
	}
	return page, err
}

func addFacetAgents(agents map[string]bool, actorJSON, patchJSON string) error {
	var actors, patches []string
	if err := json.Unmarshal([]byte(actorJSON), &actors); err != nil {
		return undecodable(runRecord, err)
	}
	if err := json.Unmarshal([]byte(patchJSON), &patches); err != nil {
		return undecodable(runRecord, err)
	}
	for _, patch := range patches {
		var names []string
		if err := json.Unmarshal([]byte(patch), &names); err != nil {
			return undecodable(runRecord, err)
		}
		actors = append(actors, names...)
	}
	for _, actor := range actors {
		if actor != "" {
			agents[actor] = true
		}
	}
	return nil
}

func applyFacetHold(page *stateport.RunListPage, read runListRead, r stateport.Run) {
	f, cursor := read.filter, read.cursor
	inRepo := f.SelectedRepos == nil || slices.Contains(f.SelectedRepos, r.Repo)
	active := r.Status == "queued" || r.Status == "running"
	if inRepo {
		page.Counts.Views["held"]++
		if active {
			page.Counts.Views["running"]--
		}
	}
	delta := facetHoldDelta(f.View, active)
	if delta == 0 {
		return
	}
	page.Counts.Repositories[r.Repo] += delta
	if page.Counts.Repositories[r.Repo] == 0 {
		delete(page.Counts.Repositories, r.Repo)
	}
	if !inRepo {
		return
	}
	page.Total += delta
	if facetCursorContains(f.Newer, cursor, r.Sequence) {
		page.Offset += delta
	}
}

func facetHoldDelta(view string, active bool) int {
	switch view {
	case "held":
		return 1
	case "running":
		if active {
			return -1
		}
	}
	return 0
}

func facetCursorContains(newer bool, cursor, sequence int64) bool {
	if newer {
		return sequence > cursor
	}
	return cursor > 0 && sequence >= cursor
}
