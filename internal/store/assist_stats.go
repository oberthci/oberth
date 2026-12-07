package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// AssistStats pages one read snapshot. It retains one page of evidence plus
// exact duration samples. Only complete runs enter the aggregate or coverage.
func (s *Store) AssistStats(ctx context.Context, f stateport.AssistStatsFilter) (model.AssistStats, error) {
	out := model.AssistStats{Since: f.Since, Until: f.Until, RowCap: stateport.AssistStatsRowCap}
	if f.Since.IsZero() || !f.Until.After(f.Since) {
		return out, refuse(invalid, nil)
	}
	read, cancel := context.WithTimeout(ctx, statsTimeout)
	defer cancel()
	tx, err := s.readers.BeginTx(read, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		if ctx.Err() == nil && read.Err() != nil {
			out.Partial, out.PartialReason = true, "time budget reached"
			out.Totals, out.Repositories = stateport.AggregateAssistStats(nil)
			return out, nil
		}
		return out, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	r := statsRead{tx: tx, out: out}
	return r.collect(ctx, read, f)
}

type statsRead struct {
	tx        *sql.Tx
	budget    statsBudget
	out       model.AssistStats
	aggregate stateport.AssistStatsAccumulator
}

func (r *statsRead) collect(parent, ctx context.Context, f stateport.AssistStatsFilter) (model.AssistStats, error) {
	var cursor statsCursor
	for {
		page, more, err := r.runs(ctx, f, cursor)
		if err == nil {
			var complete []stateport.AssistStatsRun
			complete, err = r.children(ctx, page.facts)
			r.add(complete)
		}
		if err != nil {
			if parent.Err() != nil {
				return r.out, parent.Err()
			}
			switch {
			case ctx.Err() != nil:
				r.out.PartialReason = "time budget reached"
			case errors.Is(err, errStatsBudget):
				r.out.PartialReason = err.Error()
			default:
				return r.out, err
			}
			r.out.Partial = true
			break
		}
		if !more {
			break
		}
		cursor = page.cursor
	}
	r.out.Totals, r.out.Repositories = r.aggregate.Result()
	return r.out, nil
}

func (r *statsRead) add(facts []stateport.AssistStatsRun) {
	r.aggregate.Add(facts)
	if len(facts) == 0 {
		return
	}
	covered, refusals := stateport.AssistStatsCoverage(facts)
	r.out.CoveredThrough = covered
	r.out.CoveredSequence = facts[len(facts)-1].Run.Sequence
	if refusals != nil && (r.out.RefusalsSince == nil || refusals.Before(*r.out.RefusalsSince)) {
		r.out.RefusalsSince = refusals
	}
}

func (r *statsRead) children(ctx context.Context, facts []stateport.AssistStatsRun) ([]stateport.AssistStatsRun, error) {
	for i := range facts {
		for _, load := range []func(context.Context, *stateport.AssistStatsRun) error{r.cycles, r.nodes, r.audits} {
			if err := load(ctx, &facts[i]); err != nil {
				return facts[:i], err
			}
		}
	}
	return facts, nil
}
