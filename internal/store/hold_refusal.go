package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// RefuseHold appends an audit only; it never opens a cycle or advances revision.
func (s *Store) RefuseHold(ctx context.Context, a stateport.Action, q stateport.HoldRefusal) error {
	if !q.Valid() {
		return refuse(invalid, nil)
	}
	v := stateport.HoldAudit{Kind: "refusal", Step: q.Step, RefusalReason: q.Reason, Reason: q.Reason}
	return s.change(ctx, mutation{a.Actor, "run.assist", "run", q.RunID, v}, func(tx *sql.Tx) error {
		var id string
		if err := tx.QueryRowContext(ctx, `SELECT id FROM runs WHERE id=?`, q.RunID).Scan(&id); err != nil {
			return databaseError(err)
		}
		return s.recentHoldRefusal(ctx, tx, a.Actor, q)
	})
}

// The partial index bounds repeat detection to one run's last minute, even when
// unrelated repositories or old refusals have a large audit history.
func (s *Store) recentHoldRefusal(ctx context.Context, tx *sql.Tx, actor string, q stateport.HoldRefusal) error {
	// Widen the RFC3339Nano bound one second for fractional lexical edges;
	// the exact age check below enforces the 60-second window.
	now := s.options.Clock().UTC()
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT created_at FROM audit INDEXED BY assist_refusal_time
 WHERE resource_type='run' AND action='run.assist' AND json_extract(details,'$.RefusalReason') IS NOT NULL
 AND resource_id=? AND created_at>=? AND actor=? AND json_extract(details,'$.RefusalReason')=? AND json_extract(details,'$.Step')=?
 ORDER BY id DESC LIMIT 1`, q.RunID, now.Add(-61*time.Second).Format(timestampFormat), actor, q.Reason, q.Step).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return databaseError(err)
	}
	at, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return refuse(corrupt, err)
	}
	if age := now.Sub(at); age >= 0 && age < time.Minute {
		return unchanged{}
	}
	return nil
}
