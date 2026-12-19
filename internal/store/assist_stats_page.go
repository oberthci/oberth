package store

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
)

type statsCursor int64

type statsPage struct {
	facts  []stateport.AssistStatsRun
	cursor statsCursor
}

func (r *statsRead) runs(ctx context.Context, f stateport.AssistStatsFilter, cursor statsCursor) (statsPage, bool, error) {
	page := statsPage{cursor: cursor}
	query, args := statsRunQuery(f, cursor)
	err := r.runPage(ctx, query, args, &page)
	return page, len(page.facts) == statsPageSize, err
}

func (r *statsRead) runPage(ctx context.Context, query string, args []any, page *statsPage) error {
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
		page.facts = append(page.facts, v)
	}
	return databaseError(rows.Err())
}

func statsRunQuery(f stateport.AssistStatsFilter, cursor statsCursor) (string, []any) {
	page, args := runListSelection(stateport.RunFilter{
		Repositories: f.Repositories, Since: f.Since, Until: &f.Until, Limit: statsPageSize,
	}, int64(cursor))
	columns := []string{"runs.summary", "runs.origin", "coalesce(json_extract(runs.admission,'$.plan'),'{}')", "coalesce(native_steps.value,json_extract(runs.summary,'$.steps'),'[]')"}
	query := "WITH page AS MATERIALIZED (" + page + ") SELECT runs.sequence"
	for _, col := range columns {
		query += "," + statsPayload(col)
	}
	query += ` FROM page CROSS JOIN runs ON runs.sequence=page.page_sequence
 LEFT JOIN native_steps ON native_steps.run_id=runs.id ORDER BY runs.sequence DESC`
	return query, args
}
