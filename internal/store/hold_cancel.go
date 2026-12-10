package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) cancelHoldOffers(ctx context.Context, tx *sql.Tx, a stateport.Action, input stateport.RunCancellation) (int, error) {
	id := input.ID
	var snapshot stateport.CancelHoldSnapshot
	if err := cancelOfferAudits(ctx, tx, id, &snapshot); err != nil {
		return 0, err
	}
	if err := cancelOfferCycles(ctx, tx, id, &snapshot); err != nil {
		return 0, err
	}
	holds, err := snapshot.Holds(ctx)
	if err != nil {
		return 0, err
	}
	count := 0
	for _, h := range holds {
		closed, err := cancelOfferClosed(ctx, tx, id, h)
		if err != nil {
			return 0, err
		}
		if closed {
			continue
		}
		h.SupersededBy = input.SupersededBy
		if err := s.appendAudit(ctx, tx, mutation{a.Actor, "run.assist", "run", id, h}); err != nil {
			return 0, err
		}
		count++
	}
	return count, nil
}

const cancelOfferAuditsSQL = `SELECT coalesce(json_extract(details,'$.NodeID'),''),
 coalesce(json_extract(details,'$.PodUID'),''),coalesce(json_extract(details,'$.Cycle.NativeUID'),''),
 coalesce(json_extract(details,'$.Cycle.Generation'),0),coalesce(json_extract(details,'$.Step'),''),
 coalesce(json_extract(details,'$.Cycle.Outcome'),'')
 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.Kind')='offer' AND json_type(details,'$.Cycle')='object'`

func cancelOfferAudits(ctx context.Context, tx *sql.Tx, id string, snapshot *stateport.CancelHoldSnapshot) error {
	rows, err := tx.QueryContext(ctx, cancelOfferAuditsSQL, id)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		a := stateport.HoldAudit{Kind: "offer", Cycle: &stateport.AssistCycleChange{Operation: "offer"}}
		if err := rows.Scan(&a.NodeID, &a.PodUID, &a.Cycle.NativeUID, &a.Cycle.Generation, &a.Step, &a.Cycle.Outcome); err != nil {
			return databaseError(err)
		}
		snapshot.AddOffer(a)
	}
	return databaseError(rows.Err())
}

func cancelOfferCycles(ctx context.Context, tx *sql.Tx, id string, snapshot *stateport.CancelHoldSnapshot) error {
	rows, err := tx.QueryContext(ctx, `SELECT node_id,pod_uid,native_uid,hold_generation,step,outcome FROM assist_cycles WHERE run_id=?`, id)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var c model.AssistCycle
		if err := rows.Scan(&c.NodeID, &c.PodUID, &c.NativeUID, &c.Generation, &c.Step, &c.Outcome); err != nil {
			return databaseError(err)
		}
		snapshot.AddCycle(c)
	}
	return databaseError(rows.Err())
}

const cancelOfferClosuresSQL = `SELECT coalesce(json_extract(details,'$.Kind'),''),
 coalesce(json_extract(details,'$.Cycle.Operation'),''),coalesce(json_extract(details,'$.Cycle.Outcome'),'')
 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=?
 AND (json_extract(details,'$.Kind')='offer' OR json_extract(details,'$.Cycle.Operation') IN ('resume','abandon'))`

func cancelOfferClosed(ctx context.Context, tx *sql.Tx, id string, h stateport.HoldAudit) (bool, error) {
	rows, err := tx.QueryContext(ctx, cancelOfferClosuresSQL, id, h.NodeID, h.PodUID, h.Cycle.Generation, h.Cycle.NativeUID)
	if err != nil {
		return false, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		a := stateport.HoldAudit{Cycle: &stateport.AssistCycleChange{}}
		if err := rows.Scan(&a.Kind, &a.Cycle.Operation, &a.Cycle.Outcome); err != nil {
			return false, databaseError(err)
		}
		if a.ClosesHeldInterval() {
			return true, nil
		}
	}
	return false, databaseError(rows.Err())
}
