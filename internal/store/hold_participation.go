package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Reuse the generation index; no unbounded run history or command bytes enter
// this display projection. Refuse an incomplete suffix instead of inventing it.
func (s *Store) HoldParticipants(ctx context.Context, q stateport.HoldAction) ([]model.HoldParticipant, error) {
	rows, err := s.readers.QueryContext(ctx, `SELECT details FROM audit INDEXED BY assist_audit_cycle WHERE resource_type='run' AND action='run.assist' AND resource_id=? AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=? AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=? AND json_extract(details,'$.Participant') IS NOT NULL GROUP BY actor,json_extract(details,'$.Participant.session'),json_extract(details,'$.Cycle.Operation') HAVING id=max(id) ORDER BY id DESC LIMIT 1025`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	var audits []stateport.HoldAudit
	for rows.Next() {
		var raw string
		var a stateport.HoldAudit
		if err = rows.Scan(&raw); err != nil {
			return nil, databaseError(err)
		}
		if err = json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, databaseError(err)
		}
		audits = append(audits, a)
	}
	if err = rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	if len(audits) > 1024 {
		return nil, refuse(invalid, nil)
	}
	slices.Reverse(audits)
	people := []model.HoldParticipant{}
	for _, a := range audits {
		if a.Participant != nil && a.Cycle != nil {
			people = stateport.MergeHoldParticipant(people, *a.Participant, a.Cycle.Operation)
		}
	}
	return people, nil
}

// TellHold records only a successful answer delivery, without pickup, run edits
// or an observation event. Re-reading the same receipt is idempotent.
func (s *Store) TellHold(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if q.Participant == nil || !stateport.ValidHoldParticipant(*q.Participant) || q.Cycle == nil || q.Cycle.Operation != "told" || q.Participant.Actor != a.Actor {
		return refuse(invalid, nil)
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		var found int
		err := tx.QueryRowContext(ctx, `SELECT count(*) FROM (SELECT id FROM audit INDEXED BY assist_audit_cycle WHERE resource_type='run' AND action='run.assist' AND resource_id=? AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=? AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=? AND json_extract(details,'$.Cycle.Operation')='told' AND actor=? AND coalesce(json_extract(details,'$.Participant.session'),'')=? LIMIT 1)`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID, a.Actor, q.Participant.Session).Scan(&found)
		if err != nil {
			return databaseError(err)
		}
		if found > 0 {
			return nil
		}
		return s.appendAudit(ctx, tx, mutation{a.Actor, "run.assist", "run", q.RunID, q.Audit("")})
	})
}
