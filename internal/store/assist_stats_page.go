package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

type statsCursor int64

type statsPage struct {
	facts  []stateport.AssistStatsRun
	cursor statsCursor
	count  int
}

func (r *statsRead) runs(ctx context.Context, f stateport.AssistStatsFilter, cursor statsCursor) (statsPage, bool, error) {
	page := statsPage{cursor: cursor}
	query, args := statsRunQuery(f, cursor)
	err := r.runPage(ctx, query, args, &page, f)
	return page, page.count == statsPageSize, err
}

func (r *statsRead) runPage(ctx context.Context, query string, args []any, page *statsPage, f stateport.AssistStatsFilter) error {
	rows, err := r.tx.QueryContext(ctx, query, args...)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var summary, origin, plan, steps string
		var v stateport.AssistStatsRun
		if err = rows.Scan(&page.cursor, &summary, &origin, &plan, &steps); err != nil {
			return databaseError(err)
		}
		page.count++
		if err = r.budget.take(summary, origin, plan, steps); err != nil {
			return err
		}
		for _, item := range []struct {
			body   string
			target any
			record storedRecord
		}{{summary, &v.Run.RunSummary, runRecord}, {origin, &v.Run.Origin, runRecord}, {plan, &v.Run.Admission.Plan, runRecord}, {steps, &v.Run.Steps, stepsRecord}} {
			if err = json.Unmarshal([]byte(item.body), item.target); err != nil {
				return undecodable(item.record, err)
			}
		}
		v.Run.Sequence = int64(page.cursor)
		if f.ByStart {
			at := v.Run.CreatedAt
			if v.Run.StartedAt != nil {
				at = *v.Run.StartedAt
			}
			if at.Before(f.Since) || !at.Before(f.Until) {
				continue
			}
		}
		page.facts = append(page.facts, v)
	}
	return databaseError(rows.Err())
}

func statsRunQuery(f stateport.AssistStatsFilter, cursor statsCursor) (string, []any) {
	var page string
	var args []any
	if f.ByStart {
		page, args = statsStartSelection(f, cursor)
	} else {
		page, args = runListSelection(stateport.RunFilter{
			Repositories: f.Repositories, Since: f.Since, Until: &f.Until, Limit: statsPageSize,
		}, int64(cursor))
	}
	columns := []string{"runs.summary", "runs.origin", "coalesce(json_extract(runs.admission,'$.plan'),'{}')", "coalesce(native_steps.value,json_extract(runs.summary,'$.steps'),'[]')"}
	query := "WITH page AS MATERIALIZED (" + page + ") SELECT runs.sequence"
	for _, col := range columns {
		query += "," + statsPayload(col)
	}
	query += ` FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence
 LEFT JOIN native_steps ON native_steps.run_id=runs.id ORDER BY runs.sequence DESC`
	return query, args
}

// The run and slash-range selectors use run starts, falling back to creation
// for queued runs. Widen the time-index bounds for SQLite rounding; runPage
// applies the exact timestamp bounds.
func statsStartSelection(f stateport.AssistStatsFilter, cursor statsCursor) (string, []any) {
	scope, args := scopePredicate("repositories.canonical", f.Repositories)
	query := "SELECT runs.sequence AS page_sequence FROM runs INDEXED BY assist_stats_window " +
		"JOIN repositories ON repositories.id=runs.repo_id WHERE " + scope +
		" AND " + assistStatsTime + ">=julianday(?) AND " + assistStatsTime + "<julianday(?)"
	args = append(args, f.Since.Add(-time.Second).UTC().Format(timestampFormat), f.Until.Add(time.Second).UTC().Format(timestampFormat))
	if f.RunID != "" {
		query += " AND runs.id=?"
		args = append(args, f.RunID)
	}
	return runPageQuery(query, args, stateport.RunFilter{Before: int64(cursor), Limit: statsPageSize}, "runs.sequence")
}
