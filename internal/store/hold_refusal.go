package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// RefuseHold appends an audit only; it never opens a cycle or advances revision.
func (s *Store) RefuseHold(ctx context.Context, a stateport.Action, q stateport.HoldRefusal) error {
	if !q.Valid() {
		return refuse(invalid, nil)
	}
	v := q.Audit()
	return s.change(ctx, mutation{a.Actor, "run.assist", "run", q.RunID, v}, func(tx *sql.Tx) error {
		var id string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM runs WHERE id=?`, q.RunID).Scan(&id); err != nil {
			return databaseError(err)
		}
		return s.foldHoldRefusal(ctx, tx, a.Actor, refusalWrite{q, v})
	})
}

type refusalWrite struct {
	refusal stateport.HoldRefusal
	audit   stateport.HoldAudit
}

func (s *Store) foldHoldRefusal(ctx context.Context, tx *sql.Tx, actor string, write refusalWrite) error {
	fold, err := s.recentHoldRefusal(ctx, tx, actor, write.refusal)
	if err != nil || !fold.ReasonSeen {
		return err
	}
	if fold.AttemptSeen {
		return unchanged{}
	}
	write.audit.FoldedRefusal = true
	return auditOnlyMutation{write.audit}
}

// The partial index bounds repeat detection to one run's last minute.
// Native reports are deduplicated for the lifetime of that generation.
func (s *Store) recentHoldRefusal(ctx context.Context, tx *sql.Tx, actor string, q stateport.HoldRefusal) (stateport.HoldRefusalFold, error) {
	now := s.options.Clock().UTC()
	rows, err := tx.QueryContext(ctx, `SELECT created_at,details FROM audit INDEXED BY assist_refusal_time
 WHERE resource_type='run' AND action='run.assist' AND json_extract(details,'$.RefusalReason') IS NOT NULL
 AND resource_id=? AND (? OR created_at>=?) AND (? OR actor=?)
 AND json_extract(details,'$.RefusalReason')=? AND json_extract(details,'$.Step')=?
 AND coalesce(json_extract(details,'$.NodeID'),'')=? AND coalesce(json_extract(details,'$.PodUID'),'')=?
 AND coalesce(json_extract(details,'$.Cycle.Generation'),0)=?
 AND coalesce(json_extract(details,'$.Cycle.NativeUID'),'')=?
 AND coalesce(json_extract(details,'$.Reported'),0)=?
 ORDER BY id DESC`, q.RunID, q.Reported, now.Add(-61*time.Second).Format(timestampFormat), q.Reported, actor,
		q.Reason, q.Step, q.NodeID, q.PodUID, q.Generation, q.NativeUID, q.Reported)
	var fold stateport.HoldRefusalFold
	if err != nil {
		return fold, databaseError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var raw, details string
		var audit stateport.HoldAudit
		if err := rows.Scan(&raw, &details); err != nil {
			return fold, databaseError(err)
		}
		at, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return fold, undecodable(auditRecord, err)
		}
		if err = json.Unmarshal([]byte(details), &audit); err != nil {
			return fold, undecodable(auditRecord, err)
		}
		fold.Observe(q, audit, now.Sub(at))
		if fold.ReasonSeen && fold.AttemptSeen {
			break
		}
	}
	return fold, databaseError(rows.Err())
}
