package store

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"time"
)

// HoldRecord reads only this generation's indexed audits, without command bytes.
func (s *Store) HoldRecord(ctx context.Context, q stateport.HoldAction) (model.HoldRecord, error) {
	record := model.HoldRecord{HeldNotice: model.HeldNotice{RunID: q.RunID, Step: q.Step, NodeID: q.NodeID, PodUID: q.PodUID, Generation: q.Cycle.Generation}}
	rows, err := s.readers.QueryContext(ctx, `SELECT actor,created_at,details FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=?
 ORDER BY id LIMIT 4097`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID)
	if err != nil {
		return record, databaseError(err)
	}
	defer rows.Close()
	count := 0
	for rows.Next() {
		count++
		if count > 4096 {
			return record, refuse(invalid, nil)
		}
		var actor, raw, stamp string
		if err = rows.Scan(&actor, &stamp, &raw); err != nil {
			return record, databaseError(err)
		}
		var audit stateport.HoldAudit
		if err = json.Unmarshal([]byte(raw), &audit); err != nil {
			return record, refuse(corrupt, err)
		}
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return record, refuse(corrupt, err)
		}
		stateport.ObserveHoldRecord(&record, audit, at, actor)
	}
	return record, databaseError(rows.Err())
}
