package store

import (
	"context"
	"database/sql"
	"github.com/oberthci/oberth/internal/stateport"
)

// Assist records the selected inspection intent before any native dispatch.
func (s *Store) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if !q.Valid() {
		return refuse(invalid, nil)
	}
	return s.change(ctx, mutation{a.Actor, "run.assist", "run", q.RunID, q.Audit(a.Reason)}, func(tx *sql.Tx) error {
		return s.applyHold(ctx, tx, cycleWrite{actor: a.Actor, q: q})
	}, a.Events...)
}

func (s *Store) applyHold(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	q := w.q
	r, err := loadRun(ctx, tx, q.RunID)
	if err != nil {
		return err
	}
	if r.Revision != q.Revision {
		return refuse(staleRevision, nil)
	}
	if !r.Origin.AssistRequested {
		return refuse(assistNotRequested, nil)
	}
	if err = requirePlanPath(r.Admission.Plan, stateport.Node{Path: q.Step}); err != nil {
		return err
	}
	w.run = r
	if q.Cycle != nil {
		return s.assistCycle(ctx, tx, w)
	}
	return s.recordHoldIntent(ctx, tx, w)
}

func (s *Store) recordHoldIntent(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	r, q := w.run, w.q
	if terminal(r.Status) {
		if q.Kind == "exec" {
			return refuse(terminalRun, nil)
		}
		return nil
	}
	if q.Kind == "exec" {
		r.Origin.Assisted = true
	}
	if q.Kind == "abandon" {
		_, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET outcome='abandoned',finished_at=? WHERE run_id=? AND node_id=? AND pod_uid=? AND outcome='open'`, s.options.Clock().UTC().Format(timestampFormat), r.ID, q.NodeID, q.PodUID)
		if err != nil {
			return databaseError(err)
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE runs SET origin=?,revision=revision+1 WHERE id=?`, encode(r.Origin), r.ID)
	return databaseError(err)
}
