package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type holdCancellation struct {
	run                 stateport.Run
	actor, supersededBy string
}

func (s *Store) cancelRunHolds(ctx context.Context, tx *sql.Tx, cancellation holdCancellation) (int, error) {
	count, err := s.cancelHoldOffers(ctx, tx, cancellation)
	if err != nil {
		return 0, err
	}
	return count, s.closeRunAssistCycles(ctx, tx, cancellation.run.ID, "canceled")
}

func (s *Store) cancelHoldOffers(ctx context.Context, tx *sql.Tx, cancellation holdCancellation) (int, error) {
	id := cancellation.run.ID
	var snapshot stateport.CancelHoldSnapshot
	if err := cancelOfferAudits(ctx, tx, cancellation.run, &snapshot); err != nil {
		return 0, err
	}
	if err := cancelOfferCycles(ctx, tx, id, &snapshot); err != nil {
		return 0, err
	}
	holds, err := snapshot.Holds(ctx)
	if err != nil {
		return 0, err
	}
	for _, h := range holds {
		closure, err := holdOfferClosure(ctx, tx, stateport.CancelHoldAction(id, h), stateport.HoldAudit.ClosesHeldInterval)
		if err != nil {
			return 0, err
		}
		if closure != nil {
			snapshot.Close(*closure)
		}
	}
	holds, err = snapshot.Holds(ctx)
	if err != nil {
		return 0, err
	}
	for _, h := range holds {
		h.SupersededBy = cancellation.supersededBy
		if err := s.appendAudit(ctx, tx, mutation{cancellation.actor, "run.assist", "run", id, h}); err != nil {
			return 0, err
		}
		event, err := s.cancelledHoldEvent(ctx, tx, cancellation.run, h)
		if err != nil {
			return 0, err
		}
		if _, err := s.insertHoldEnd(ctx, tx, event); err != nil {
			return 0, err
		}
	}
	return len(holds), nil
}

func (s *Store) cancelledHoldEvent(ctx context.Context, tx *sql.Tx, r stateport.Run, h stateport.HoldAudit) (stateport.EventWrite, error) {
	q := stateport.CancelHoldAction(r.ID, h)
	// Cancellation needs only refusal details and participation. Other actions
	// can be numerous even on one generation.
	record, err := readHoldRecord(ctx, tx, q, true)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	people, err := readHoldParticipants(ctx, tx, q)
	if err != nil {
		return stateport.EventWrite{}, err
	}
	return stateport.CancelledHoldEvent(r, record, people, s.options.Clock().UTC())
}

func (s *Store) insertHoldEnd(ctx context.Context, tx *sql.Tx, event stateport.EventWrite) (bool, error) {
	var recorded bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM events WHERE dedupe=?)`, event.Dedupe).Scan(&recorded)
	if err != nil || recorded {
		return false, databaseError(err)
	}
	_, err = s.insertEvent(ctx, tx, event)
	return err == nil, err
}

const cancelOfferAuditsSQL = `SELECT coalesce(json_extract(details,'$.Kind'),''),
 coalesce(json_extract(details,'$.Cycle.Operation'),''),
 coalesce(json_extract(details,'$.NodeID'),''),coalesce(json_extract(details,'$.PodUID'),''),
 coalesce(json_extract(details,'$.Cycle.NativeUID'),''),coalesce(json_extract(details,'$.Cycle.Generation'),0),
 coalesce(json_extract(details,'$.Step'),''),coalesce(json_extract(details,'$.Cycle.Outcome'),'')
 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_type(details,'$.Cycle')='object'
 AND (json_extract(details,'$.Kind')='offer' OR json_extract(details,'$.Cycle.Operation')='abandon')`

func cancelOfferAudits(ctx context.Context, tx *sql.Tx, r stateport.Run, snapshot *stateport.CancelHoldSnapshot) error {
	rows, err := tx.QueryContext(ctx, cancelOfferAuditsSQL, r.ID)
	if err != nil {
		return databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		a := stateport.HoldAudit{Cycle: &stateport.AssistCycleChange{}}
		if err := rows.Scan(&a.Kind, &a.Cycle.Operation, &a.NodeID, &a.PodUID, &a.Cycle.NativeUID, &a.Cycle.Generation, &a.Step, &a.Cycle.Outcome); err != nil {
			return databaseError(err)
		}
		snapshot.AddAudit(a, r.Origin.NativeUID())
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
 AND (json_extract(details,'$.Kind')='offer' OR json_extract(details,'$.Cycle.Operation') IN ('resume','abandon_ack','finish'))`

func holdOfferClosure(ctx context.Context, tx *sql.Tx, q stateport.HoldAction, closes func(stateport.HoldAudit) bool) (*stateport.HoldAudit, error) {
	rows, err := tx.QueryContext(ctx, cancelOfferClosuresSQL, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		a := stateport.HoldAudit{NodeID: q.NodeID, PodUID: q.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: q.Cycle.NativeUID, Generation: q.Cycle.Generation}}
		if err := rows.Scan(&a.Kind, &a.Cycle.Operation, &a.Cycle.Outcome); err != nil {
			return nil, databaseError(err)
		}
		if closes(a) {
			return &a, nil
		}
	}
	return nil, databaseError(rows.Err())
}
