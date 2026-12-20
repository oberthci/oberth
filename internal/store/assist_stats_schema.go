package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// This existing index locates undecodable creation timestamps on runs with a
// known start. Valid cohort membership goes through the run-list creation filter.
const assistStatsTime = `julianday(coalesce(json_extract(summary,'$.started_at'),json_extract(summary,'$.created_at')))`

func (r *statsRead) checkStatsCreation(ctx context.Context, f stateport.AssistStatsFilter) error {
	scope, args := scopePredicate("repositories.canonical", f.Repositories)
	rows, err := r.tx.QueryContext(ctx, `SELECT runs.summary -> '$.created_at'
 FROM runs INDEXED BY assist_stats_window JOIN repositories ON repositories.id=runs.repo_id
 WHERE `+assistStatsTime+`>=julianday(?) AND `+assistStatsTime+`<julianday(?) AND `+scope+`
 AND (json_type(summary,'$.created_at') NOT IN ('text','null') OR
      (json_type(summary,'$.created_at')='text' AND julianday(json_extract(summary,'$.created_at')) IS NULL))`,
		append([]any{f.Since.UTC().Format(timestampFormat), f.Until.UTC().Format(timestampFormat)}, args...)...)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return databaseError(err)
		}
		var created time.Time
		if err := json.Unmarshal([]byte(raw), &created); err != nil {
			return undecodable(runRecord, err)
		}
	}
	return databaseError(rows.Err())
}
