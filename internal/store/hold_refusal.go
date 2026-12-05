package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// RefuseHold appends an audit only; it never opens a cycle or advances revision.
func (s *Store) RefuseHold(ctx context.Context, a stateport.Action, q stateport.HoldRefusal) error {
	if q.RunID == "" || publicerr.CheckMessage(q.Reason, 80) != nil {
		return refuse(invalid, nil)
	}
	v := stateport.HoldAudit{Kind: "refusal", Step: q.Step, RefusalReason: q.Reason, Reason: q.Reason}
	return s.change(ctx, mutation{a.Actor, "run.assist", "run", q.RunID, v}, func(tx *sql.Tx) error {
		var id string
		return databaseError(tx.QueryRowContext(ctx, `SELECT id FROM runs WHERE id=?`, q.RunID).Scan(&id))
	})
}
