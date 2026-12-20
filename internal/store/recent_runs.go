package store

import (
	"bytes"
	"cmp"
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"modernc.org/sqlite"
)

// recentRunsQuery walks the run_history index once per named repository and
// stops after its newest runs on any branch or tag, so the read costs the same
// however long a history is. CROSS JOIN keeps this loop order after ANALYZE.
const recentRunsQuery = `SELECT selection.key,runs.sequence,runs.id,runs.status,runs.ref,json_extract(runs.summary,'$.created_at'),runs.origin,` + recentRunDisplayReason + `
FROM json_each(?) AS selection CROSS JOIN repositories ON repositories.canonical=selection.value
CROSS JOIN runs ON runs.sequence IN(SELECT recent.sequence FROM runs AS recent
WHERE recent.repo_id=repositories.id ORDER BY recent.sequence DESC LIMIT ?)`

// Derive pass qualification from the admitted plan, including finished runs
// whose saved summary has no qualification. Only selected rows' plans are read;
// the workflow and steps never leave storage for a summary or history strip.
const runDisplayReasonStart = `coalesce(CASE WHEN runs.status='passed' THEN
(SELECT json_extract(value,'$.credential_reason') FROM `

const runDisplayReasonEnd = `
WHERE coalesce(json_extract(value,'$.credential_reason'),'')<>'' LIMIT 1) END,
json_extract(runs.summary,'$.display_reason'),'')`

const runDisplayReasonQuery = runDisplayReasonStart + `json_each(runs.admission,'$.plan.entries')` + runDisplayReasonEnd

// Extract just the plan and keep its entry objects in SQLite's binary form.
// The subquery reads and extracts the admission once, including historical
// text and UTF-8 BLOB admissions that SQLite accepts as JSON.
const recentRunDisplayReason = runDisplayReasonStart + `
(SELECT jsonb_extract(runs.admission,'$.plan') AS body LIMIT 1) AS plan
CROSS JOIN jsonb_each(CASE WHEN oberth_plan_may_qualify(plan.body) THEN plan.body END,'$.entries') AS entry` + runDisplayReasonEnd

const qualifiedRunSummary = `json_set(runs.summary,'$.display_reason',` + runDisplayReasonQuery + `)`

// A binary plan without the key or an escape cannot contain a qualification.
// An escaped key goes through SQLite's normal JSON lookup.
//
//nolint:gochecknoinits // Register the deterministic read function before any database opens.
func init() {
	sqlite.MustRegisterDeterministicScalarFunction("oberth_plan_may_qualify", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		plan, _ := args[0].([]byte)
		return bytes.Contains(plan, []byte("credential_reason")) || bytes.ContainsRune(plan, '\\'), nil
	})
}

type recentRun struct {
	sequence int64
	mark     stateport.RunMark
}

// RecentRuns returns each named repository's newest runs on any branch or tag,
// at most limit (1 to RecentRunLimit) each, oldest first, in one read. The names
// are the caller's scope: a repository outside them is never read, and one
// without runs has no entry.
func (s *Store) RecentRuns(ctx context.Context, repositories []string, limit int) (map[string][]stateport.RunMark, error) {
	if repositories == nil || len(repositories) > stateport.RunPageLimit || limit < 1 || limit > stateport.RecentRunLimit {
		return nil, refuse(invalid, nil)
	}
	rows, err := s.readers.QueryContext(ctx, recentRunsQuery, encode(repositories), limit)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	recent := make(map[string][]recentRun, len(repositories))
	for rows.Next() {
		selection, run, err := readRecentRun(rows)
		if err != nil {
			return nil, err
		}
		name := repositories[selection]
		recent[name] = append(recent[name], run)
	}
	if err := rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	out := make(map[string][]stateport.RunMark, len(recent))
	for repo, runs := range recent {
		// Order only one bounded strip at a time, after the SQL read.
		slices.SortFunc(runs, func(a, b recentRun) int { return cmp.Compare(a.sequence, b.sequence) })
		marks := make([]stateport.RunMark, len(runs))
		for i, run := range runs {
			marks[i] = run.mark
		}
		out[repo] = marks
	}
	return out, nil
}

func readRecentRun(rows *sql.Rows) (int, recentRun, error) {
	var selection int
	var run recentRun
	var created sql.NullString
	var origin string
	mark := &run.mark
	if err := rows.Scan(&selection, &run.sequence, &mark.ID, &mark.Status, &mark.Ref, &created, &origin, &mark.DisplayReason); err != nil {
		return 0, recentRun{}, databaseError(err)
	}
	if err := json.Unmarshal([]byte(origin), &mark.Origin); err != nil {
		return 0, recentRun{}, undecodable(runRecord, err)
	}
	if created.Valid {
		var err error
		if mark.CreatedAt, err = time.Parse(time.RFC3339Nano, created.String); err != nil {
			return 0, recentRun{}, undecodable(runRecord, err)
		}
	}
	return selection, run, nil
}
