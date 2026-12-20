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
	return readHoldParticipants(ctx, s.readers, q)
}

func readHoldParticipants(ctx context.Context, db holdAuditReader, q stateport.HoldAction) ([]model.HoldParticipant, error) {
	rows, err := db.QueryContext(ctx, `WITH matching AS (
 SELECT id,details,actor,json_extract(details,'$.Participant.label') AS label,
 json_extract(details,'$.Participant.host') AS host,json_extract(details,'$.Participant.session') AS session,
 json_extract(details,'$.Cycle.Operation') AS operation,json_extract(details,'$.Participant.told_via[0]') AS delivery
 FROM audit INDEXED BY assist_audit_cycle WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=? AND json_extract(details,'$.Participant') IS NOT NULL
 ) SELECT details,participant_group FROM (SELECT id,details,
 dense_rank() OVER (ORDER BY actor,label,host,session,operation,delivery) AS participant_group,
 row_number() OVER (receipt ORDER BY id) AS first,
 row_number() OVER (receipt ORDER BY id DESC) AS last
 FROM matching WINDOW receipt AS (PARTITION BY actor,label,host,session,operation,delivery)
 ) WHERE first=1 OR last=1 ORDER BY id DESC LIMIT 2049`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	var audits []stateport.HoldAudit
	for rows.Next() {
		var raw string
		var group int
		var a stateport.HoldAudit
		if err = rows.Scan(&raw, &group); err != nil {
			return nil, databaseError(err)
		}
		if group > 1024 {
			return nil, refuse(invalid, nil)
		}
		if err = json.Unmarshal([]byte(raw), &a); err != nil {
			return nil, undecodable(auditRecord, err)
		}
		audits = append(audits, a)
	}
	if err = rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	if len(audits) > 2048 {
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

// TellHold records delivery or inspection without a cycle or run edit.
// Re-reading the same observation is idempotent.
func (s *Store) TellHold(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if !stateport.ValidHoldObservation(q, a.Actor) {
		return refuse(invalid, nil)
	}
	path := ""
	if len(q.Participant.ToldVia) == 1 {
		path = q.Participant.ToldVia[0]
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		var found int
		err := tx.QueryRowContext(ctx, `SELECT count(*) FROM (
 SELECT id FROM audit INDEXED BY assist_audit_cycle WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=? AND json_extract(details,'$.Cycle.Generation')=?
 AND json_extract(details,'$.Cycle.NativeUID')=? AND json_extract(details,'$.Cycle.Operation')=? AND actor=?
 AND coalesce(json_extract(details,'$.Participant.session'),'')=? AND coalesce(json_extract(details,'$.Participant.label'),'')=?
 AND coalesce(json_extract(details,'$.Participant.host'),'')=? AND coalesce(json_extract(details,'$.Participant.told_via[0]'),'')=?
 AND coalesce(json_extract(details,'$.Delivery'),'')=? AND coalesce(json_extract(details,'$.Participant.client_name'),'')=? LIMIT 1
 )`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID, q.Cycle.Operation, a.Actor,
			q.Participant.Session, q.Participant.Label, q.Participant.Host, path, q.Delivery, q.Participant.ClientName).Scan(&found)
		if err != nil {
			return databaseError(err)
		}
		if found > 0 {
			return nil
		}
		return s.appendAudit(ctx, tx, mutation{a.Actor, "run.assist", "run", q.RunID, q.Audit("")})
	})
}
