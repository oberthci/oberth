package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) cancelHoldOffers(ctx context.Context, tx *sql.Tx, a stateport.Action, input stateport.RunCancellation) (int, error) {
	id := input.ID
	f := stateport.AssistStatsRun{}
	var err error
	f.Audits, err = cancelOfferAudits(ctx, tx, id)
	if err != nil {
		return 0, err
	}
	f.Cycles, err = cancelOfferCycles(ctx, tx, id)
	if err != nil {
		return 0, err
	}
	holds, err := stateport.CancelHoldOffers(ctx, f)
	if err != nil {
		return 0, err
	}
	for _, h := range holds {
		h.SupersededBy = input.SupersededBy
		if err := s.appendAudit(ctx, tx, mutation{a.Actor, "run.assist", "run", id, h}); err != nil {
			return 0, err
		}
	}
	return len(holds), nil
}

func cancelOfferAudits(ctx context.Context, tx *sql.Tx, id string) ([]stateport.AssistStatsAudit, error) {
	rows, err := tx.QueryContext(ctx, `SELECT details FROM audit INDEXED BY assist_audit_cycle WHERE resource_type='run' AND action='run.assist' AND resource_id=? ORDER BY id`, id)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	out := []stateport.AssistStatsAudit{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, databaseError(err)
		}
		var v stateport.AssistStatsAudit
		if err := json.Unmarshal([]byte(raw), &v.HoldAudit); err != nil {
			return nil, refuse(corrupt, err)
		}
		out = append(out, v)
	}
	return out, databaseError(rows.Err())
}

func cancelOfferCycles(ctx context.Context, tx *sql.Tx, id string) ([]model.AssistCycle, error) {
	rows, err := tx.QueryContext(ctx, `SELECT node_id,pod_uid,native_uid,hold_generation,step,outcome FROM assist_cycles WHERE run_id=?`, id)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	out := []model.AssistCycle{}
	for rows.Next() {
		var c model.AssistCycle
		if err := rows.Scan(&c.NodeID, &c.PodUID, &c.NativeUID, &c.Generation, &c.Step, &c.Outcome); err != nil {
			return nil, databaseError(err)
		}
		out = append(out, c)
	}
	return out, databaseError(rows.Err())
}
