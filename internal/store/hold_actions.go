package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/stateport"
)

// Assist records native offer receipts or action intent before native dispatch.
func (s *Store) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if !q.Valid() {
		return refuse(invalid, nil)
	}
	if q.Kind == "offer" {
		if a.Actor != "" || a.Reason != "" || len(a.Events) != 0 {
			return refuse(invalid, nil)
		}
		recorded, err := holdOfferRecorded(ctx, s.readers, q)
		if err != nil || recorded {
			return err
		}
		return s.observe(ctx, func(tx *sql.Tx) error {
			if err := s.applyHold(ctx, tx, cycleWrite{q: q}); err != nil {
				return err
			}
			return s.appendAudit(ctx, tx, mutation{"", "run.assist", "run", q.RunID, q.Audit("")})
		})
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
	if r.Revision != q.Revision && q.Cycle.Operation != "abandon_ack" {
		return refuse(staleRevision, nil)
	}
	if !r.Origin.AssistRequested {
		return refuse(assistNotRequested, nil)
	}
	if err = requirePlanPath(r.Admission.Plan, stateport.Node{Path: q.Step}); err != nil {
		return err
	}
	if q.RefusalReason != "" {
		if err := s.foldHoldRefusal(ctx, tx, w.actor, refusalWrite{q.Refusal(), q.Audit("")}); err != nil {
			return err
		}
	}
	w.run = r
	if q.Kind == "offer" {
		return s.holdOffer(ctx, tx, w)
	}
	return s.applyHoldCycle(ctx, tx, w)
}

func (s *Store) applyHoldCycle(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	q, r := w.q, w.run
	if r.Origin.NativeUID() != q.Cycle.NativeUID {
		return refuse(conflict, nil)
	}
	switch q.Cycle.Operation {
	case "abandon", "abandon_ack":
		return s.releaseHold(ctx, tx, w)
	}
	if terminal(r.Status) {
		return refuse(conflict, nil)
	}
	if q.Cycle.FixSHA != "" {
		if err := checkCommitDispatch(ctx, tx, w); err != nil {
			return err
		}
	}
	return s.assistCycle(ctx, tx, w)
}
