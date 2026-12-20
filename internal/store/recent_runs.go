package store

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// recentRunsQuery walks the run_history index once per named repository and
// stops after its newest runs on any branch or tag, so the read costs the same
// however long a history is. CROSS JOIN keeps this loop order after ANALYZE.
const recentRunsQuery = `SELECT selection.key,runs.sequence,runs.id,runs.status,runs.ref,json_extract(runs.summary,'$.created_at'),runs.origin,` + recentRunDisplayReasonQuery + `
FROM json_each(?) AS selection CROSS JOIN repositories ON repositories.canonical=selection.value
CROSS JOIN runs ON runs.sequence IN(SELECT recent.sequence FROM runs AS recent
WHERE recent.repo_id=repositories.id ORDER BY recent.sequence DESC LIMIT ?)`

// A JSONB-looking BLOB may also be valid text, but SQLite reads it as binary
// first. Flag 4 checks only its outer header, without parsing the contents.
const recentRunDisplayReasonQuery = `coalesce(CASE WHEN runs.status='passed' THEN
CASE WHEN json_valid(runs.admission,4) OR oberth_reason_free_json(CAST(runs.admission AS BLOB))=0
THEN ` + admittedReasonQuery + ` END END,` + savedDisplayReasonQuery + `)`

// Derive pass qualification from the admitted plan, including finished runs
// whose saved summary has no qualification. jsonb_each passes binary entries
// to json_extract, so only the admission itself needs text conversion.
const admittedReasonQuery = `(SELECT json_extract(value,'$.credential_reason') FROM jsonb_each(runs.admission,'$.plan.entries')
WHERE coalesce(json_extract(value,'$.credential_reason'),'')<>'' LIMIT 1)`
const savedDisplayReasonQuery = `json_extract(runs.summary,'$.display_reason'),''`
const runDisplayReasonQuery = `coalesce(CASE WHEN runs.status='passed' THEN
` + admittedReasonQuery + ` END,
` + savedDisplayReasonQuery + `)`

const qualifiedRunSummary = `json_set(runs.summary,'$.display_reason',` + runDisplayReasonQuery + `)`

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
