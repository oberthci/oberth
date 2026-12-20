package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// HoldRecord streams this generation's indexed audits with bounded memory.
// Scalar facts cover every row; refusal history has its own explicit window.
func (s *Store) HoldRecord(ctx context.Context, q stateport.HoldAction) (model.HoldRecord, error) {
	return readHoldRecord(ctx, s.readers, q, false)
}

type holdAuditReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func readHoldRecord(ctx context.Context, db holdAuditReader, q stateport.HoldAction, refusalsOnly bool) (model.HoldRecord, error) {
	record := model.HoldRecord{HeldNotice: model.HeldNotice{RunID: q.RunID, Step: q.Step, NodeID: q.NodeID, PodUID: q.PodUID, Generation: q.Cycle.Generation}}
	query := `SELECT actor,created_at,details FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=?`
	if refusalsOnly {
		query += ` AND json_extract(details,'$.RefusalReason') IS NOT NULL`
	}
	rows, err := db.QueryContext(ctx, query+` ORDER BY id`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID)
	if err != nil {
		return record, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var actor, raw, stamp string
		if err = rows.Scan(&actor, &stamp, &raw); err != nil {
			return record, databaseError(err)
		}
		var audit stateport.HoldAudit
		if err = json.Unmarshal([]byte(raw), &audit); err != nil {
			return record, undecodable(auditRecord, err)
		}
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			return record, undecodable(auditRecord, err)
		}
		stateport.ObserveHoldRecord(&record, audit, at, actor)
	}
	return record, databaseError(rows.Err())
}
