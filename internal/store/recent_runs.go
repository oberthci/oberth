package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// recentRunsQuery walks the run_ref index once per named repository and branch and
// stops after its newest runs, so the read costs the same however long a
// history is. CROSS JOIN keeps this order after ANALYZE. Rows come oldest
// first within each repository.
const recentRunsQuery = `SELECT repositories.canonical,runs.id,runs.status,runs.ref,json_extract(runs.summary,'$.created_at'),runs.origin,` + runDisplayReasonQuery + `
FROM json_each(?) AS selection CROSS JOIN repositories ON repositories.canonical=selection.key
CROSS JOIN runs ON runs.sequence IN(SELECT recent.sequence FROM runs AS recent
WHERE recent.repo_id=repositories.id AND recent.ref=json_extract(selection.value,'$.Ref') AND recent.sequence<=json_extract(selection.value,'$.Through') ORDER BY recent.sequence DESC LIMIT ?)`

// Derive pass qualification from the admitted plan, including finished runs
// whose saved summary has no qualification. Only selected rows' plans are read;
// the workflow and steps never leave storage for a summary or history strip.
const runDisplayReasonQuery = `coalesce(CASE WHEN runs.status='passed' THEN
(SELECT json_extract(value,'$.credential_reason') FROM json_each(runs.admission,'$.plan.entries')
WHERE coalesce(json_extract(value,'$.credential_reason'),'')<>'' LIMIT 1) END,
json_extract(runs.summary,'$.display_reason'),'')`

const qualifiedRunSummary = `json_set(runs.summary,'$.display_reason',` + runDisplayReasonQuery + `)`

// RecentRuns returns the newest RecentRunLimit runs on each repository's selected
// branch, oldest first, in one read. Repositories outside the scope are never read.
func (s *Store) RecentRuns(ctx context.Context, repositories map[string]stateport.RunHistory) (map[string][]stateport.RunMark, error) {
	if repositories == nil || len(repositories) > stateport.RunPageLimit {
		return nil, refuse(invalid, nil)
	}
	rows, err := s.readers.QueryContext(ctx, recentRunsQuery+` ORDER BY repositories.id,runs.sequence`, encode(repositories), stateport.RecentRunLimit)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string][]stateport.RunMark{}
	for rows.Next() {
		var repo string
		var created sql.NullString
		var origin string
		var mark stateport.RunMark
		if err := rows.Scan(&repo, &mark.ID, &mark.Status, &mark.Ref, &created, &origin, &mark.DisplayReason); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(origin), &mark.Origin); err != nil {
			return nil, undecodable(runRecord, err)
		}
		if created.Valid {
			if mark.CreatedAt, err = time.Parse(time.RFC3339Nano, created.String); err != nil {
				return nil, undecodable(runRecord, err)
			}
		}
		out[repo] = append(out[repo], mark)
	}
	return out, databaseError(rows.Err())
}
