package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// AssistStats uses a single read snapshot and bounds runs, cycles, nodes and
// audit rows independently. Only fully loaded runs contribute to a partial result.
func (s *Store) AssistStats(ctx context.Context, f stateport.AssistStatsFilter) (model.AssistStats, error) {
	out := model.AssistStats{Since: f.Since, Until: f.Until, RowCap: stateport.AssistStatsRowCap}
	if f.Since.IsZero() || !f.Until.After(f.Since) {
		return out, refuse(invalid, nil)
	}
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return out, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	facts, capped, err := statsRuns(ctx, tx, f)
	if err != nil {
		return out, err
	}
	out.Partial = capped
	facts, partial, err := statsChildren(ctx, tx, facts)
	if err != nil {
		return out, err
	}
	out.Partial = out.Partial || partial
	out.CoveredThrough, out.RefusalsSince = stateport.AssistStatsCoverage(facts)
	out.Totals, out.Repositories = stateport.AggregateAssistStats(facts)
	return out, nil
}

func statsChildren(ctx context.Context, tx *sql.Tx, facts []stateport.AssistStatsRun) ([]stateport.AssistStatsRun, bool, error) {
	cycles, nodes, audits := statsBudget{}, statsBudget{}, statsBudget{}
	for i := range facts {
		v := &facts[i]
		if err := statsCycles(ctx, tx, v, &cycles); err != nil {
			return nil, false, err
		}
		if err := statsNodes(ctx, tx, v, &nodes); err != nil {
			return nil, false, err
		}
		if err := statsAudits(ctx, tx, v, &audits); err != nil {
			return nil, false, err
		}
		// A full budget cannot prove this run was loaded completely, even
		// when its last query returned exactly the remaining number of rows.
		// Stop here so no older run is included with missing children.
		if cycles.full() || nodes.full() || audits.full() {
			return facts[:i], true, nil
		}
	}
	return facts, false, nil
}

type statsBudget struct{ count int }

func (b *statsBudget) full() bool { return b.count >= stateport.AssistStatsRowCap }
func (b *statsBudget) left() int  { return stateport.AssistStatsRowCap - b.count }

func statsRuns(ctx context.Context, tx *sql.Tx, f stateport.AssistStatsFilter) ([]stateport.AssistStatsRun, bool, error) {
	scope, args := scopePredicate("repositories.canonical", f.Repositories)
	query := `SELECT runs.summary,runs.origin,coalesce(json_extract(runs.admission,'$.plan'),'{}'),coalesce(native_steps.value,json_extract(runs.summary,'$.steps'),'[]')
 FROM runs INDEXED BY assist_stats_window JOIN repositories ON repositories.id=runs.repo_id
 LEFT JOIN native_steps ON native_steps.run_id=runs.id
 WHERE ` + assistStatsTime + `>=julianday(?) AND ` + assistStatsTime + `<julianday(?) AND ` + scope + `
 AND (json_extract(runs.origin,'$.assist_requested')=1 OR json_extract(runs.origin,'$.assisted')=1
 OR json_extract(runs.origin,'$.hold_excluded')=1 OR coalesce(json_extract(runs.origin,'$.resumed_from'),'')<>'')
 ORDER BY ` + assistStatsTime + ` DESC,runs.sequence DESC LIMIT ?`
	// SQLite dates have millisecond precision. Widen the index bounds, then
	// apply exact RFC3339Nano comparisons before including a run in the cohort.
	args = append([]any{f.Since.Add(-time.Second).Format(timestampFormat), f.Until.Add(time.Second).Format(timestampFormat)}, args...)
	rows, err := tx.QueryContext(ctx, query, append(args, stateport.AssistStatsRowCap)...)
	if err != nil {
		return nil, false, databaseError(err)
	}
	defer rows.Close()
	out := []stateport.AssistStatsRun{}
	count := 0
	for rows.Next() {
		count++
		var summary, origin, plan, steps string
		var v stateport.AssistStatsRun
		if err = rows.Scan(&summary, &origin, &plan, &steps); err != nil {
			return nil, false, databaseError(err)
		}
		for _, item := range []struct {
			body   string
			target any
		}{{summary, &v.Run.RunSummary}, {origin, &v.Run.Origin}, {plan, &v.Run.Admission.Plan}, {steps, &v.Run.Steps}} {
			if err = json.Unmarshal([]byte(item.body), item.target); err != nil {
				return nil, false, refuse(corrupt, err)
			}
		}
		at := v.Run.CreatedAt
		if v.Run.StartedAt != nil {
			at = *v.Run.StartedAt
		}
		if !at.Before(f.Since) && at.Before(f.Until) {
			out = append(out, v)
		}
	}
	return out, count == stateport.AssistStatsRowCap, databaseError(rows.Err())
}

func statsCycles(ctx context.Context, tx *sql.Tx, f *stateport.AssistStatsRun, b *statsBudget) error {
	if b.full() {
		return nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? ORDER BY seq LIMIT ?`, f.Run.ID, b.left())
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		c, err := scanAssistCycle(rows)
		if err != nil {
			return databaseError(err)
		}
		f.Cycles = append(f.Cycles, c)
		b.count++
	}
	return databaseError(rows.Err())
}

func statsNodes(ctx context.Context, tx *sql.Tx, f *stateport.AssistStatsRun, b *statsBudget) error {
	if b.full() || len(f.Cycles) == 0 {
		return nil
	}
	ids := make([]string, 0, len(f.Cycles))
	for _, c := range f.Cycles {
		ids = append(ids, c.NodeID)
	}
	rows, err := tx.QueryContext(ctx, `SELECT value FROM nodes WHERE run_id=? AND node_id IN (SELECT value FROM json_each(?)) ORDER BY node_id LIMIT ?`, f.Run.ID, encode(ids), b.left())
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if err = rows.Scan(&raw); err != nil {
			return databaseError(err)
		}
		n, err := decodeNode(raw)
		if err != nil {
			return refuse(corrupt, err)
		}
		f.Nodes = append(f.Nodes, n)
		b.count++
	}
	return databaseError(rows.Err())
}

func statsAudits(ctx context.Context, tx *sql.Tx, f *stateport.AssistStatsRun, b *statsBudget) error {
	if b.full() {
		return nil
	}
	// This prefix of assist_audit_cycle seeks to one run. Its natural index
	// order needs no unbounded sort; aggregation is independent of audit order.
	rows, err := tx.QueryContext(ctx, `SELECT id,details,created_at FROM audit INDEXED BY assist_audit_cycle WHERE resource_type='run' AND action='run.assist' AND resource_id=? LIMIT ?`, f.Run.ID, b.left())
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw, at string
		var v stateport.AssistStatsAudit
		if err = rows.Scan(&v.ID, &raw, &at); err != nil {
			return databaseError(err)
		}
		if err = json.Unmarshal([]byte(raw), &v.HoldAudit); err != nil {
			return refuse(corrupt, err)
		}
		v.At, err = time.Parse(time.RFC3339Nano, at)
		if err != nil {
			return refuse(corrupt, err)
		}
		f.Audits = append(f.Audits, v)
		b.count++
	}
	return databaseError(rows.Err())
}
