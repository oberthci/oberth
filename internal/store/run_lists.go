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
	branch := repositoryBranchFilter(filter)
	switch {
	case branch:
		result, size, err = s.readRunPageRows(ctx, tx, runRowRead{query: page, args: args, repository: true})
	case reuseRunFirstPage(filter):
		result, size, err = s.readRunPageRows(ctx, tx, runRowRead{query: page, args: args})
	default:
		result, size, err = readHistoryRows(ctx, tx, runHistoryQuery(page, false), args)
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
	if repositoryBranchFilter(f) {
		return repositoryBranchSelection(f, before)
	}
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

func repositoryBranchFilter(f stateport.RunFilter) bool {
	return f.LatestRepository && f.CurrentRefs && strings.HasPrefix(f.Ref, "refs/heads/")
}

// An exact current branch can acquire a tested result by delivery. Compare
// the delivery time with the newest direct run's creation time, then load
// the winning run through the usual history projection.
func repositoryBranchSelection(f stateport.RunFilter, before int64) (string, []any) {
	direct, args := runPredicateFor(f, "candidate")
	promoted := f
	promoted.Ref, promoted.CurrentRefs = "", false
	landing, landingArgs := runPredicateFor(promoted, "candidate")
	landingArgs = append([]any{f.Ref}, landingArgs...)
	args = append(append(args, landingArgs...), landingArgs...)
	delivery := `SELECT d.rowid FROM publications d
 JOIN promotions p ON p.repo_id=d.repo_id AND p.id=json_extract(d.value,'$.promotion_id')
 JOIN runs candidate ON candidate.id=d.run_id AND candidate.repo_id=d.repo_id
 WHERE d.status='delivered' AND p.status='passed' AND candidate.status='passed'
 AND d.repo_id=repositories.id AND json_extract(d.value,'$.ref')=?
 AND json_extract(d.value,'$.ref')=json_extract(p.value,'$.target_ref')
 AND json_extract(d.value,'$.object_sha')=json_extract(p.value,'$.result_sha')
 AND json_extract(d.value,'$.commit_sha')=json_extract(p.value,'$.result_sha')
 AND NOT EXISTS (SELECT 1 FROM receive_heads h
   WHERE h.repo_id=d.repo_id AND h.ref=json_extract(d.value,'$.ref') AND h.deleted=1)
 AND ` + landing
	order := ` ORDER BY rtrim(json_extract(d.value,'$.updated_at'),'Z') DESC,candidate.sequence DESC LIMIT 1`
	// A known direct timestamp supplies an index range: older deliveries cannot
	// win. The NULL case retains unknown-time deliveries only without a direct run.
	seek := `CASE WHEN repositories.at IS NOT NULL THEN (` + delivery + `
 AND rtrim(json_extract(d.value,'$.updated_at'),'Z')>repositories.at` + order + `)
 ELSE (` + delivery + ` AND (repositories.sequence IS NULL
 OR rtrim(json_extract(d.value,'$.updated_at'),'Z') IS NOT NULL)` + order + `) END`
	query := `WITH direct AS MATERIALIZED (
 SELECT repositories.id,repositories.canonical,runs.sequence,rtrim(json_extract(runs.summary,'$.created_at'),'Z') AS at
 FROM repositories LEFT JOIN runs ON runs.sequence=(
   SELECT candidate.sequence FROM runs AS candidate
   WHERE candidate.repo_id=repositories.id AND ` + direct + ` ORDER BY candidate.sequence DESC LIMIT 1
 )
 ), results(repo_id,sequence,at,landed) AS (
 SELECT id,sequence,at,0 FROM direct WHERE sequence IS NOT NULL
 UNION ALL
 SELECT candidate.repo_id,candidate.sequence,rtrim(json_extract(d.value,'$.updated_at'),'Z'),1
 FROM direct AS repositories JOIN publications d ON d.rowid=` + seek + `
 JOIN runs candidate ON candidate.id=d.run_id AND candidate.repo_id=d.repo_id
 ), ranked AS (
 SELECT sequence,row_number() OVER (PARTITION BY repo_id ORDER BY at DESC,landed,sequence DESC) AS position
 FROM results
 ) SELECT sequence AS page_sequence FROM ranked WHERE position=1`
	f.Before = before
	return runPageQuery(query, args, f, "sequence")
}

// Fence page selection before loading any payload. Cast validated UTF-8 BLOBs
// to TEXT so jsonb reuses SQLite's validation parse cache. The materialized
// binary body then serves all three admission consumers without reparsing.
func runHistoryQuery(page string, newer bool) string {
	order := " ORDER BY runs.sequence DESC"
	if newer {
		order = " ORDER BY runs.sequence ASC"
	}
	return runHistoryColumns(page, order, false, runDefaultBranch)
}

func runHistoryColumns(page, order string, retain bool, defaultBranch string) string {
	return projectRunHistory(page, order, retain, runHistoryView{defaultBranch: defaultBranch})
}

// The service drops steps and their detail cursor from every list record.
// Omit them before decoding while retaining the complete history projection
// for generic Runs, repository panels and detail readers.
func runListHistoryQuery(page string, retain bool) string {
	order := " ORDER BY runs.sequence DESC"
	if retain {
		// The retained reader sorts compact rows after projection.
		order = ""
	}
	return projectRunHistory(page, order, retain, runHistoryView{defaultBranch: runDefaultBranch, list: true})
}

func runRepositoryHistoryQuery(page string, retain bool) string {
	order := " ORDER BY runs.sequence DESC"
	if retain {
		order = ""
	}
	return projectRunHistory(page, order, retain, runHistoryView{defaultBranch: runRepositoryDefaultBranch, repository: true})
}

// runHistoryView names the display branch source; list omits step detail.
type runHistoryView struct {
	defaultBranch string
	list          bool
	repository    bool
}

func projectRunHistory(page, order string, retain bool, view runHistoryView) string {
	binary := strings.NewReplacer("json_extract(runs.advice_body,", "jsonb_extract(runs.advice_body,", "json_each(", "jsonb_each(")
	project := func(query string) string {
		return binary.Replace(strings.ReplaceAll(query, runAdviceBody, "runs.advice_body"))
	}
	advice, branch := project(runAdviceAdmission), project(view.defaultBranch)
	var facts, join, extra, fingerprint, reason string
	if retain {
		bindings := project(runAdviceBindings)
		facts = runHistoryExportFacts(bindings)
		join = " CROSS JOIN export_facts ON export_facts.body IS " + bindings
		branch = "coalesce(json_extract(export_facts.main,'$[1]'),'')"
		extra = `,runs.input_type,runs.summary,runs.input_hash,runs.status,export_facts.complete`
		fingerprint = `,typeof(runs.admission) AS input_type,oberth_run_input_hash(runs.admission) AS input_hash`
	}
	// Branch winners need not share plans. Visit each entry path only once
	// when projecting their advice. The existing byte
	// precheck rejects only bodies that cannot contain a credential reason.
	if view.repository {
		advice = strings.Replace(advice, runAdvicePathMatch, "json_extract(value,'$.plan_path') IN (json_extract(runs.summary,'$.failure.failed_step'),'')", 1)
		advice = strings.ReplaceAll(advice, "json_extract(runs.summary,'$.failure.failed_step')", "runs.failed_step")
		fingerprint += ",json_extract(runs.summary,'$.failure.failed_step') AS failed_step"
		reason = strings.Replace(runDisplayReasonQuery, "runs.status='passed'", "runs.status='passed' AND oberth_may_name_reason(CAST(runs.admission AS BLOB))", 1)
	}
	if retain && view.repository {
		// Extract the wide array once, before the equality join visits pairs.
		body := "jsonb(" + strings.Replace(runAdviceBody, "THEN runs.admission END", "THEN CAST(runs.admission AS TEXT) END", 1) + ")"
		fingerprint += "," + strings.ReplaceAll(project(runAdviceEntries), "runs.advice_body", body) + " AS plan_entries"
		entries := "runs.plan_entries"
		// Share only the narrow display advice. Pass qualification and export
		// completeness retain their own per-row/snapshot rules.
		shared := strings.Replace(project(runAdviceAdmission), runAdvicePathMatch, "json_extract(value,'$.plan_path') IN (plans.failed_step,'')", 1)
		shared = strings.ReplaceAll(shared, project(runAdviceEntries), "plans.entries")
		facts += `, advice_inputs AS MATERIALIZED (
SELECT DISTINCT ` + entries + ` AS entries,runs.failed_step FROM admitted AS runs
), advice_facts AS MATERIALIZED (
SELECT entries,failed_step,` + shared + ` AS advice FROM advice_inputs AS plans)`
		join += " CROSS JOIN advice_facts AS plans ON plans.entries IS " + entries + " AND plans.failed_step IS runs.failed_step"
		advice = "plans.advice"
	}
	if (retain || view.list) && !view.repository {
		planFacts, planJoin, displayReason := runHistoryPlanFacts(project(runAdviceEntries), advice)
		facts, join, reason = facts+planFacts, join+planJoin, displayReason
		advice = "plans.advice"
	}
	// Only readable bodies reach the display reader; retain historical JSON5/JSONB
	// and otherwise let the saved summary reason or empty fallback apply. Read the
	// original by primary key only when the converted body cannot serve it.
	fallback := `(SELECT CASE WHEN json_valid(raw.admission,10) THEN raw.admission END
FROM runs AS raw WHERE raw.sequence=runs.sequence)`
	summarySource := qualifiedRunSummary
	if reason != "" {
		summarySource = strings.Replace(summarySource, runDisplayReasonQuery, reason, 1)
	}
	summary := binary.Replace(strings.ReplaceAll(summarySource, "runs.admission", "coalesce(runs.advice_body,"+fallback+")"))
	if view.list {
		summary = `json_remove(` + summary + `,'$.steps','$.next_step_offset')`
	}
	columns := strings.Replace(historyPayloadColumns, "summary", summary+" AS summary", 1)
	raw, source := "", "page CROSS JOIN runs ON runs.sequence=page.page_sequence"
	if retain && view.repository {
		// Stream each raw payload once into the admitted materialization. The
		// offset fences flattening without copying wide admissions to a second
		// temporary table before fingerprinting and projecting their bytes.
		raw = `, selected AS NOT MATERIALIZED (SELECT ` + historyPayloadColumns + `,status,admission FROM ` + source + ` LIMIT -1 OFFSET 0)`
		source = "selected AS runs"
	}
	return `WITH page AS MATERIALIZED (` + page + `)` + raw + `, admitted AS MATERIALIZED (
SELECT ` + historyPayloadColumns + `,runs.status,runs.admission IS NOT NULL AS has_admission` + fingerprint + `,
jsonb(` + strings.Replace(runAdviceBody, "THEN runs.admission END", "THEN CAST(runs.admission AS TEXT) END", 1) + `) AS advice_body
FROM ` + source + `)` + facts + `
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
