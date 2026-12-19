package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

const historyPayloadColumns = `repo_id,sequence,revision,summary,origin,release,step_count,steps_planned_exact,
steps_pending,steps_queued,steps_running,steps_passed,steps_failed,steps_skipped,steps_unknown`

// Runs filters and selects latest groups before applying the descending cursor.
func (s *Store) Runs(ctx context.Context, filter stateport.RunFilter) ([]stateport.Run, error) {
	if err := validateRunFilter(filter); err != nil {
		return nil, err
	}
	if filter.Cursor != "" || filter.Before != 0 {
		return s.readRuns(ctx, filter)
	}
	return s.sharedRunPage(ctx, filter)
}

func (s *Store) readRuns(ctx context.Context, filter stateport.RunFilter) ([]stateport.Run, error) {
	rows, _, err := s.readRunPage(ctx, filter)
	return rows, err
}

func (s *Store) readRunPage(ctx context.Context, filter stateport.RunFilter) ([]stateport.Run, int, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, 0, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	before := filter.Before
	if filter.Cursor != "" {
		sequence, err := runCursor(ctx, tx, filter)
		if err != nil {
			return nil, 0, err
		}
		if before == 0 || sequence < before {
			before = sequence
		}
	}
	page, args := runListSelection(filter, before)
	var result []stateport.Run
	var size int
	if !reuseRunFirstPage(filter) {
		// Repository panels keep their existing projection path.
		result, size, err = readHistoryRows(ctx, tx, runHistoryQuery(page, false), args)
	} else {
		result, size, err = s.readRunRows(ctx, tx, page, args)
	}
	if err != nil {
		return nil, 0, err
	}
	return result, size + cap(result)*int(reflect.TypeFor[stateport.Run]().Size()), nil
}

func runCursor(ctx context.Context, tx *sql.Tx, filter stateport.RunFilter) (int64, error) {
	predicate, args := scopePredicate("repositories.canonical", filter.Repositories)
	var sequence int64
	err := tx.QueryRowContext(ctx, `SELECT runs.sequence FROM runs JOIN repositories ON repositories.id=runs.repo_id
WHERE `+predicate+` AND runs.id=?`, append(args, filter.Cursor)...).Scan(&sequence)
	return sequence, databaseError(err)
}

func runListSelection(f stateport.RunFilter, before int64) (string, []any) {
	latest := f.LatestRepository || f.Latest && !f.CurrentRefs
	if latest && (f.HoldFinishedSince == nil || f.Active) {
		return latestRunSelection(f, before)
	}
	predicate, args := runPredicate(f)
	source, sourceArgs := runReadSource(f)
	args = append(sourceArgs, args...)
	group, projection := "repo_id", ""
	if latest && !f.LatestRepository {
		group += ",group_ref"
		projection = ",runs.ref AS group_ref"
	}
	query := `WITH filtered AS(SELECT runs.repo_id,runs.sequence` + projection + `
FROM ` + source + ` WHERE ` + predicate + `) SELECT sequence AS page_sequence FROM filtered WHERE 1`
	if latest {
		query += " AND sequence IN (SELECT max(sequence) FROM filtered GROUP BY " + group + ")"
	}
	f.Before = before
	page, args := runPageQuery(query, args, f, "sequence")
	return page, args
}

// Seek one matching sequence per repository or ref before loading any payload.
// Filters belong inside the seek; the cursor belongs outside so an older run
// cannot replace a group's latest run on the next page.
func latestRunSelection(f stateport.RunFilter, before int64) (string, []any) {
	predicate, args := runPredicateFor(f, "candidate")
	groups, ref := "", ""
	if !f.LatestRepository {
		scope, scopeArgs := scopePredicate("repositories.canonical", f.Repositories)
		groups = ` JOIN (SELECT DISTINCT runs.repo_id,runs.ref FROM runs JOIN repositories ON repositories.id=runs.repo_id WHERE ` + scope + `) AS groups ON groups.repo_id=repositories.id`
		ref = ` AND candidate.ref=groups.ref`
		args = append(scopeArgs, args...)
	}
	query := `SELECT runs.sequence AS page_sequence
FROM repositories` + groups + ` JOIN runs ON runs.sequence=(SELECT candidate.sequence FROM runs AS candidate
WHERE candidate.repo_id=repositories.id` + ref + ` AND ` + predicate + ` ORDER BY candidate.sequence DESC LIMIT 1) WHERE 1`
	f.Before = before
	page, args := runPageQuery(query, args, f, "runs.sequence")
	return page, args
}

// Fence page selection before loading any payload. Cast validated UTF-8 BLOBs
// to TEXT so jsonb reuses SQLite's validation parse cache. The materialized
// binary body then serves all three admission consumers without reparsing.
func runHistoryQuery(page string, newer bool) string {
	order := " ORDER BY runs.sequence DESC"
	if newer {
		order = " ORDER BY runs.sequence ASC"
	}
	return runHistoryColumns(page, order, false)
}

func runHistoryColumns(page, order string, retain bool) string {
	binary := strings.NewReplacer("json_extract(runs.advice_body,", "jsonb_extract(runs.advice_body,", "json_each(", "jsonb_each(")
	project := func(query string) string {
		return binary.Replace(strings.ReplaceAll(query, runAdviceBody, "runs.advice_body"))
	}
	advice, branch := project(runAdviceAdmission), project(runDefaultBranch)
	var facts, join, extra string
	if retain {
		bindings := project(runAdviceBindings)
		mainExport := binary.Replace(strings.ReplaceAll(runMainExportSource, runAdviceBindings, "body"))
		facts = runHistoryExportFacts(bindings, mainExport)
		join = " CROSS JOIN export_facts ON export_facts.body IS " + bindings
		branch = "coalesce(json_extract(export_facts.main,'$[1]'),'')"
		extra = `,runs.summary,(SELECT raw.admission FROM runs AS raw WHERE raw.sequence=runs.sequence),runs.status,export_facts.complete`
	}
	// Only readable bodies reach the display reader; retain historical JSON5/JSONB
	// and otherwise let the saved summary reason or empty fallback apply. Read the
	// original by primary key only when the converted body cannot serve it.
	fallback := `(SELECT CASE WHEN json_valid(raw.admission,10) THEN raw.admission END
FROM runs AS raw WHERE raw.sequence=runs.sequence)`
	summary := binary.Replace(strings.ReplaceAll(qualifiedRunSummary, "runs.admission", "coalesce(runs.advice_body,"+fallback+")"))
	columns := strings.Replace(historyPayloadColumns, "summary", summary+" AS summary", 1)
	return `WITH page AS MATERIALIZED (` + page + `), admitted AS MATERIALIZED (
SELECT ` + historyPayloadColumns + `,runs.status,runs.admission IS NOT NULL AS has_admission,
jsonb(` + strings.Replace(runAdviceBody, "THEN runs.admission END", "THEN CAST(runs.admission AS TEXT) END", 1) + `) AS advice_body
FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence)` + facts + `
SELECT ` + columns + `,has_admission,` + advice + `,` + branch + extra + `
FROM admitted AS runs` + join + order
}

func runPageQuery(query string, args []any, f stateport.RunFilter, column string) (string, []any) {
	order, comparison := " DESC", "<?"
	if f.Newer {
		order, comparison = " ASC", ">?"
	}
	if f.Before > 0 {
		query += " AND " + column + comparison
		args = append(args, f.Before)
	}
	return query + " ORDER BY " + column + order + " LIMIT ?", append(args, f.Limit)
}

func runPredicate(f stateport.RunFilter) (string, []any) { return runPredicateFor(f, "runs") }

func runPredicateFor(f stateport.RunFilter, table string) (string, []any) {
	predicate, args := scopePredicate("repositories.canonical", f.Repositories)
	if f.CurrentRefs {
		predicate += currentRefPredicate(table)
	}
	for _, v := range []struct {
		column  string
		value   any
		present bool
	}{
		{table + ".status", f.Status, f.Status != ""},
		{"json_extract(" + table + ".summary,'$.commit_sha')", f.CommitSHA, f.CommitSHA != ""},
		{table + ".ref", f.Ref, f.Ref != ""},
		{"json_extract(" + table + ".origin,'$.actor')", f.Actor, f.Actor != ""},
		{"json_extract(" + table + ".origin,'$.trigger')", f.Trigger, f.Trigger != ""},
	} {
		if v.present {
			predicate += " AND " + v.column + "=?"
			args = append(args, v.value)
		}
	}
	// Acceptance stamps creation in canonical UTC RFC3339Nano. Removing Z
	// preserves exact ordering between integral and fractional seconds.
	created := "rtrim(json_extract(" + table + ".summary,'$.created_at'),'Z')"
	if !f.Since.IsZero() {
		predicate += " AND " + created + ">=?"
		args = append(args, strings.TrimSuffix(f.Since.UTC().Format(time.RFC3339Nano), "Z"))
	}
	if f.Until != nil {
		predicate += " AND " + created + "<?"
		args = append(args, strings.TrimSuffix(f.Until.UTC().Format(time.RFC3339Nano), "Z"))
	}
	if f.AfterSequence > 0 {
		predicate += " AND " + table + ".sequence>?"
		args = append(args, f.AfterSequence)
	}
	if f.Active {
		predicate += ` AND ` + table + `.status IN ('queued','running')`
	}
	if f.SkipResumed {
		predicate += ` AND ` + unresumed(table)
	}
	if f.RefGlob != "" {
		predicate += ` AND ` + table + `.ref GLOB ?`
		args = append(args, f.RefGlob)
	}
	if f.HoldCandidatesOnly {
		predicate += " AND " + holdOriginPredicate(table)
	}
	if f.Query != "" {
		predicate += ` AND oberth_contains_fold(?,` + table + `.id,repositories.canonical,` + table + `.ref,coalesce(json_extract(` + table + `.summary,'$.commit_sha'),''))`
		args = append(args, f.Query)
	}
	return predicate, args
}

type historyJSON struct{ summary, origin, admission string }

func scanHistory(rows *sql.Rows) (stateport.Run, int, error) {
	r, n, _, err := scanHistoryFields(rows)
	return r, n, err
}

func scanHistoryFields(rows *sql.Rows, extra ...any) (stateport.Run, int, historyJSON, error) {
	var r stateport.Run
	var data historyJSON
	destinations := []any{&r.RepositoryID, &r.Sequence, &r.Revision, &data.summary, &data.origin, &r.Release, &r.Total, &r.Exact, &r.Pending,
		&r.Queued, &r.Running, &r.Passed, &r.Failed, &r.Skipped, &r.Unknown, &r.HasAdmission, &data.admission, &r.DefaultBranchRef}
	err := rows.Scan(append(destinations, extra...)...)
	if err != nil {
		return r, 0, data, databaseError(err)
	}
	counts := r.LogicalStepCounts
	if err := errors.Join(json.Unmarshal([]byte(data.summary), &r.RunSummary), json.Unmarshal([]byte(data.origin), &r.Origin), json.Unmarshal([]byte(data.admission), &r.Admission)); err != nil {
		return r, 0, data, undecodable(runRecord, err)
	}
	r.LogicalStepCounts = counts
	return r, 4 * (len(data.summary) + len(data.origin) + len(data.admission) + len(r.DefaultBranchRef)), data, nil
}

func validateRunFilter(f stateport.RunFilter) error {
	if f.Limit < 1 || f.Limit > stateport.RunPageLimit || f.Before < 0 || (f.Status != "" && !f.Status.Valid()) {
		return refuse(invalid, nil)
	}
	if f.Trigger != "" && !f.Trigger.Valid() {
		return refuse(invalidTrigger, nil)
	}
	if f.RefGlob != "" && !stateport.ValidRefGlob(f.RefGlob) {
		return refuse(invalidGlob, nil)
	}
	if strings.IndexByte(f.Cursor, 0) >= 0 {
		return refuse(invalid, nil)
	}
	return nil
}

// unresumed is the SQL form of a run that resumed no other run.
func unresumed(table string) string {
	return "coalesce(json_extract(" + table + ".origin,'$.resumed_from'),'')=''"
}

// Current candidates lead their run lookups so grouping cannot walk old history.
// Other reads retain their status and repository/history seeks. Active runs
// lead once through the status index rather than once for each repository.
func runReadSource(f stateport.RunFilter) (string, []any) {
	if source, args := holdCandidateSource(f); source != "" {
		return source, args
	}
	indexed, join := "", " JOIN "
	if !f.Since.IsZero() || f.Until != nil {
		indexed = " INDEXED BY run_history"
	} else if f.Active {
		indexed, join = " INDEXED BY run_status", " CROSS JOIN "
	}
	return "runs" + indexed + join + "repositories ON repositories.id=runs.repo_id", nil
}

func readHistoryRows(ctx context.Context, tx *sql.Tx, query string, args []any) ([]stateport.Run, int, error) {
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]stateport.Run, 0)
	size := 128
	for rows.Next() {
		r, n, err := scanHistory(rows)
		if err != nil {
			return nil, 0, err
		}
		result = append(result, r)
		size += n
	}
	return result, size, databaseError(rows.Err())
}
