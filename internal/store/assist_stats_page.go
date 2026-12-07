package store

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

type statsCursor struct {
	at       float64
	sequence int64
}

type statsPage struct {
	facts  []stateport.AssistStatsRun
	cursor statsCursor
	count  int
}

type statsPageQuery struct {
	query string
	args  []any
}

func (r *statsRead) runs(ctx context.Context, f stateport.AssistStatsFilter, cursor statsCursor) (statsPage, bool, error) {
	page := statsPage{cursor: cursor}
	for _, q := range statsRunQueries(f, cursor) {
		if err := r.runPage(ctx, q, &page, f); err != nil {
			return page, false, err
		}
		if page.count == statsPageSize {
			return page, true, nil
		}
	}
	return page, false, nil
}

func (r *statsRead) runPage(ctx context.Context, q statsPageQuery, page *statsPage, f stateport.AssistStatsFilter) error {
	rows, err := r.tx.QueryContext(ctx, q.query+" LIMIT ?", append(q.args, statsPageSize-page.count)...)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var summary, origin, plan, steps string
		var v stateport.AssistStatsRun
		if err = rows.Scan(&page.cursor.at, &page.cursor.sequence, &summary, &origin, &plan, &steps); err != nil {
			return databaseError(err)
		}
		if err = r.budget.take(summary, origin, plan, steps); err != nil {
			return err
		}
		page.count++
		for _, item := range []struct {
			body   string
			target any
		}{{summary, &v.Run.RunSummary}, {origin, &v.Run.Origin}, {plan, &v.Run.Admission.Plan}, {steps, &v.Run.Steps}} {
			if err = json.Unmarshal([]byte(item.body), item.target); err != nil {
				return refuse(corrupt, err)
			}
		}
		v.Run.Sequence = page.cursor.sequence
		at := v.Run.CreatedAt
		if v.Run.StartedAt != nil {
			at = *v.Run.StartedAt
		}
		if !at.Before(f.Since) && at.Before(f.Until) {
			page.facts = append(page.facts, v)
		}
	}
	return databaseError(rows.Err())
}

func statsRunQueries(f stateport.AssistStatsFilter, cursor statsCursor) []statsPageQuery {
	scope, args := scopePredicate("repositories.canonical", f.Repositories)
	columns := []string{"runs.summary", "runs.origin", "coalesce(json_extract(runs.admission,'$.plan'),'{}')", "coalesce(native_steps.value,json_extract(runs.summary,'$.steps'),'[]')"}
	query := "SELECT " + assistStatsTime + ",runs.sequence"
	for _, col := range columns {
		query += "," + statsPayload(col)
	}
	query += ` FROM runs INDEXED BY assist_stats_window JOIN repositories ON repositories.id=runs.repo_id
 LEFT JOIN native_steps ON native_steps.run_id=runs.id
 WHERE ` + assistStatsTime + `>=julianday(?) AND ` + assistStatsTime + `<julianday(?) AND ` + scope + `
 AND (json_extract(runs.origin,'$.assist_requested')=1 OR json_extract(runs.origin,'$.assisted')=1
 OR json_extract(runs.origin,'$.hold_excluded')=1 OR coalesce(json_extract(runs.origin,'$.resumed_from'),'')<>'')`
	// Widen SQLite's millisecond precision bounds and filter exact timestamps below.
	args = append([]any{f.Since.Add(-time.Second).Format(timestampFormat), f.Until.Add(time.Second).Format(timestampFormat)}, args...)
	order := " ORDER BY 1 DESC,2 DESC"
	if cursor.sequence == 0 {
		return []statsPageQuery{{query + order, args}}
	}
	// Seek the two disjoint cursor ranges separately. Ordering the equal-start
	// range only by sequence avoids SQLite sorting an expression-index constant.
	same := query + " AND " + assistStatsTime + "=? AND runs.sequence<? ORDER BY runs.sequence DESC"
	sameArgs := append(append([]any{}, args...), cursor.at, cursor.sequence)
	olderArgs := append([]any{}, args...)
	olderArgs[1] = cursor.at
	return []statsPageQuery{{same, sameArgs}, {query + order, olderArgs}}
}
