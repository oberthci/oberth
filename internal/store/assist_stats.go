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
			var empty stateport.AssistStatsAccumulator
			out.Totals, out.Repositories = empty.Result()
			return out, ctx.Err()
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
			if addErr := r.add(ctx, complete); addErr != nil {
				err = addErr
			}
		}
		if err == nil {
			err = ctx.Err()
		}
		if parent.Err() != nil {
			return r.out, parent.Err()
		}
		if err != nil {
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
	if parent.Err() != nil {
		return r.out, parent.Err()
	}
	if ctx.Err() != nil {
		r.out.Partial, r.out.PartialReason = true, "time budget reached"
	}
	return r.out, nil
}

func (r *statsRead) add(ctx context.Context, facts []stateport.AssistStatsRun) error {
	n, err := r.aggregate.Add(ctx, facts)
	facts = facts[:n]
	if len(facts) == 0 {
		return err
	}
	covered, refusals := stateport.AssistStatsCoverage(facts)
	r.out.CoveredThrough = covered
	r.out.CoveredSequence = facts[len(facts)-1].Run.Sequence
	if refusals != nil && (r.out.RefusalsSince == nil || refusals.Before(*r.out.RefusalsSince)) {
		r.out.RefusalsSince = refusals
	}
	return err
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
