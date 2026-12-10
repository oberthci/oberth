package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"reflect"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// Keep the current-cycle set separate from outer predicates (including an
// empty repository scope). LIMIT -1 prevents predicate pushdown; it has no cap.
const openHoldRunIDs = `SELECT DISTINCT run_id FROM assist_cycles INDEXED BY assist_open_node WHERE outcome='open' LIMIT -1`

const historyColumns = `repo_id,sequence,revision,summary,origin,release,step_count,steps_planned_exact,
steps_pending,steps_queued,steps_running,steps_passed,steps_failed,steps_skipped,steps_unknown,has_admission`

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
	query, args := runListQuery(filter, before)
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, 0, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	result := make([]stateport.Run, 0)
	size := 128
	for rows.Next() {
		r, bytes, err := scanHistory(rows)
		if err != nil {
			return nil, 0, err
		}
		result = append(result, r)
		size += bytes
	}
	return result, size + cap(result)*int(reflect.TypeFor[stateport.Run]().Size()), databaseError(rows.Err())
}

func runCursor(ctx context.Context, tx *sql.Tx, filter stateport.RunFilter) (int64, error) {
	predicate, args := scopePredicate("repositories.canonical", filter.Repositories)
	var sequence int64
	err := tx.QueryRowContext(ctx, `SELECT runs.sequence FROM runs JOIN repositories ON repositories.id=runs.repo_id
WHERE `+predicate+` AND runs.id=?`, append(args, filter.Cursor)...).Scan(&sequence)
	return sequence, databaseError(err)
}

func runListQuery(f stateport.RunFilter, before int64) (string, []any) {
	if (f.Latest || f.LatestRepository) && (f.OpenHolds == nil || !*f.OpenHolds) {
		return latestRunQuery(f, before)
	}
	predicate, args := runPredicate(f)
	query := `WITH filtered AS(SELECT runs.repo_id,runs.sequence,runs.revision,` + qualifiedRunSummary + ` AS summary,runs.origin,runs.release,runs.step_count,
runs.steps_planned_exact,runs.steps_pending,runs.steps_queued,runs.steps_running,runs.steps_passed,runs.steps_failed,
runs.steps_skipped,runs.steps_unknown,runs.admission IS NOT NULL AS has_admission
FROM ` + runReadSource(f) + ` WHERE ` + predicate + `) SELECT ` + historyColumns + ` FROM filtered WHERE 1`
	if f.Latest || f.LatestRepository {
		group := "repo_id"
		if !f.LatestRepository {
			group += ",json_extract(summary,'$.ref')"
		}
		query += " AND sequence IN (SELECT max(sequence) FROM filtered GROUP BY " + group + ")"
	}
	if before > 0 {
		query += ` AND sequence<?`
		args = append(args, before)
	}
	query += ` ORDER BY sequence DESC LIMIT ?`
	return query, append(args, f.Limit)
}

// Seek one matching sequence per repository or ref before loading any payload.
// Filters belong inside the seek; the cursor belongs outside so an older run
// cannot replace a group's latest run on the next page.
func latestRunQuery(f stateport.RunFilter, before int64) (string, []any) {
	predicate, args := runPredicate(f)
	groups, ref := "", ""
	if !f.LatestRepository {
		scope, scopeArgs := scopePredicate("repositories.canonical", f.Repositories)
		groups = ` JOIN (SELECT DISTINCT runs.repo_id,runs.ref FROM runs JOIN repositories ON repositories.id=runs.repo_id WHERE ` + scope + `) AS groups ON groups.repo_id=repositories.id`
		ref = ` AND candidate.ref=groups.ref`
		args = append(scopeArgs, args...)
	}
	query := `SELECT runs.repo_id,runs.sequence,runs.revision,` + qualifiedRunSummary + `,runs.origin,runs.release,runs.step_count,
runs.steps_planned_exact,runs.steps_pending,runs.steps_queued,runs.steps_running,runs.steps_passed,runs.steps_failed,
runs.steps_skipped,runs.steps_unknown,runs.admission IS NOT NULL
FROM repositories` + groups + ` JOIN runs ON runs.sequence=(SELECT candidate.sequence FROM runs AS candidate
WHERE candidate.repo_id=repositories.id` + ref + ` AND ` + strings.ReplaceAll(predicate, "runs.", "candidate.") + ` ORDER BY candidate.sequence DESC LIMIT 1) WHERE 1`
	if before > 0 {
		query += ` AND runs.sequence<?`
		args = append(args, before)
	}
	return query + ` ORDER BY runs.sequence DESC LIMIT ?`, append(args, f.Limit)
}

func runPredicate(f stateport.RunFilter) (string, []any) {
	predicate, args := scopePredicate("repositories.canonical", f.Repositories)
	for _, v := range []struct {
		column  string
		value   any
		present bool
	}{
		{"runs.status", f.Status, f.Status != ""},
		{"json_extract(runs.summary,'$.commit_sha')", f.CommitSHA, f.CommitSHA != ""},
		{"runs.ref", f.Ref, f.Ref != ""},
		{"json_extract(runs.origin,'$.actor')", f.Actor, f.Actor != ""},
		{"json_extract(runs.origin,'$.trigger')", f.Trigger, f.Trigger != ""},
	} {
		if v.present {
			predicate += " AND " + v.column + "=?"
			args = append(args, v.value)
		}
	}
	// Acceptance stamps creation in canonical UTC RFC3339Nano. Removing Z
	// preserves exact ordering between integral and fractional seconds.
	created := "rtrim(json_extract(runs.summary,'$.created_at'),'Z')"
	if !f.Since.IsZero() {
		predicate += " AND " + created + ">=?"
		args = append(args, strings.TrimSuffix(f.Since.UTC().Format(time.RFC3339Nano), "Z"))
	}
	if f.Until != nil {
		predicate += " AND " + created + "<?"
		args = append(args, strings.TrimSuffix(f.Until.UTC().Format(time.RFC3339Nano), "Z"))
	}
	if f.HoldFinishedSince != nil {
		predicate += ` AND (runs.status IN ('queued','running') OR json_extract(runs.summary,'$.finished_at') IS NULL OR rtrim(json_extract(runs.summary,'$.finished_at'),'Z')>=?)`
		args = append(args, strings.TrimSuffix(f.HoldFinishedSince.UTC().Format(time.RFC3339Nano), "Z"))
	}
	if f.OpenHolds != nil && !*f.OpenHolds {
		predicate += " AND runs.id NOT IN (" + openHoldRunIDs + ")"
	}
	if f.Active {
		predicate += ` AND runs.status IN ('queued','running')`
	}
	if f.SkipResumed {
		predicate += ` AND ` + unresumed("runs")
	}
	if f.RefGlob != "" {
		predicate += ` AND runs.ref GLOB ?`
		args = append(args, f.RefGlob)
	}
	return predicate, args
}

func scanHistory(rows *sql.Rows) (stateport.Run, int, error) {
	var r stateport.Run
	var summary, origin string
	err := rows.Scan(&r.RepositoryID, &r.Sequence, &r.Revision, &summary, &origin, &r.Release, &r.Total, &r.Exact, &r.Pending,
		&r.Queued, &r.Running, &r.Passed, &r.Failed, &r.Skipped, &r.Unknown, &r.HasAdmission)
	if err != nil {
		return r, 0, databaseError(err)
	}
	counts := r.LogicalStepCounts
	if json.Unmarshal([]byte(summary), &r.RunSummary) != nil || json.Unmarshal([]byte(origin), &r.Origin) != nil {
		return r, 0, refuse(corrupt, nil)
	}
	r.LogicalStepCounts = counts
	// Charge decoded strings, pointers and slices from their input lengths.
	// No second JSON encoding is needed to size a cache miss.
	return r, 4 * (len(summary) + len(origin)), nil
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

// Creation can cross sequence and start-clock order. Scope seeks use the
// existing repository/history index; creation bounds apply before aggregation.
func runReadSource(f stateport.RunFilter) string {
	if f.OpenHolds != nil && *f.OpenHolds {
		return "(" + openHoldRunIDs + ") AS open_holds CROSS JOIN runs ON runs.id=open_holds.run_id JOIN repositories ON repositories.id=runs.repo_id"
	}
	indexed := ""
	if !f.Since.IsZero() || f.Until != nil {
		indexed = " INDEXED BY run_history"
	} else if f.Active {
		indexed = " INDEXED BY run_status"
	}
	return "runs" + indexed + " JOIN repositories ON repositories.id=runs.repo_id"
}
