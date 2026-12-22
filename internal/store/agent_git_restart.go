package store

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
)

// RecoverGitLeases removes deadline extensions left by a previous server.
// Call only after gaining exclusive Git ownership, before accepting transfers.
func (s *Store) RecoverGitLeases(ctx context.Context) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT id,value FROM agent_leases WHERE json_extract(value,'$.Source')='git'`)
		if err != nil {
			return databaseError(err)
		}
		var leases []stateport.AgentLease
		err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
			var lease stateport.AgentLease
			var raw string
			if err := rows.Scan(&lease.Key, &raw); err != nil {
				return databaseError(err)
			}
			if err := json.Unmarshal([]byte(raw), &lease); err != nil {
				return databaseError(err)
			}
			leases = append(leases, lease)
			return nil
		})
		if err != nil {
			return err
		}
		for _, lease := range leases {
			limit := lease.Action.At.Add(stateport.AgentLeaseTTL).UnixNano()
			if _, err := tx.ExecContext(ctx, `UPDATE agent_leases SET expires_at=? WHERE id=? AND expires_at>?`, limit, lease.Key, limit); err != nil {
				return databaseError(err)
			}
		}
		return nil
	})
}
