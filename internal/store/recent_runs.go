package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// recentRunsQuery walks the run_history index once per named repository and
// stops after its newest runs, so the read costs the same however long a
// history is. Rows come oldest first within each repository.
const recentRunsQuery = `SELECT repositories.canonical,runs.id,runs.status,runs.ref,json_extract(runs.summary,'$.created_at'),runs.origin,` + runDisplayReasonQuery + `
FROM repositories JOIN runs ON runs.sequence IN(SELECT recent.sequence FROM runs AS recent
WHERE recent.repo_id=repositories.id ORDER BY recent.sequence DESC LIMIT ?)
WHERE `

// Derive pass qualification from the admitted plan, including finished runs
// whose saved summary has no qualification. Only selected rows' plans are read;
// the workflow and steps never leave storage for a summary or history strip.
const runDisplayReasonQuery = `coalesce(CASE WHEN runs.status='passed' THEN
(SELECT json_extract(value,'$.credential_reason') FROM json_each(runs.admission,'$.plan.entries')
WHERE coalesce(json_extract(value,'$.credential_reason'),'')<>'' LIMIT 1) END,
json_extract(runs.summary,'$.display_reason'),'')`

const qualifiedRunSummary = `json_set(runs.summary,'$.display_reason',` + runDisplayReasonQuery + `)`

// RecentRuns returns each named repository's newest RecentRunLimit runs, oldest
// first, in one read. The names are the caller's scope: a repository outside
// them is never read, and a named repository without runs has no entry.
func (s *Store) RecentRuns(ctx context.Context, repositories []string) (map[string][]stateport.RunMark, error) {
	if repositories == nil || len(repositories) > stateport.RunPageLimit {
		return nil, refuse(invalid, nil)
	}
	predicate, args := scopePredicate("repositories.canonical", repositories)
	rows, err := s.readers.QueryContext(ctx, recentRunsQuery+predicate+` ORDER BY repositories.id,runs.sequence`,
		append([]any{stateport.RecentRunLimit}, args...)...)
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
			return nil, refuse(corrupt, err)
		}
		if created.Valid {
			if mark.CreatedAt, err = time.Parse(time.RFC3339Nano, created.String); err != nil {
				return nil, refuse(corrupt, err)
			}
		}
		out[repo] = append(out[repo], mark)
	}
	return out, databaseError(rows.Err())
}
