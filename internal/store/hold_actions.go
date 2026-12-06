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
	if q.RefusalReason != "" {
		if err := s.recentHoldRefusal(ctx, tx, w.actor, stateport.HoldRefusal{RunID: q.RunID, Step: q.Step, Reason: q.RefusalReason}); err != nil {
			return err
		}
	}
	w.run = r
	return s.assistCycle(ctx, tx, w)
}
