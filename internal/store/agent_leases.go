package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

const agentLeaseSchema = `
CREATE TABLE agent_leases (
 id TEXT PRIMARY KEY,
 owner TEXT NOT NULL,
 expires_at INTEGER NOT NULL,
 value TEXT NOT NULL
);
`

const agentLeaseUplinkLimit = 64

func migrateAgentLeases(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, agentLeaseSchema)
	return err
}

func (s *Store) BookAgentLease(ctx context.Context, key string, lease stateport.AgentLease) (bool, error) {
	var accepted bool
	err := s.observe(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE expires_at<=?`, lease.Action.At.UnixNano()); err != nil {
			return databaseError(err)
		}
		expires := lease.Action.At.Add(stateport.AgentLeaseTTL).UnixNano()
		result, err := tx.ExecContext(ctx, `INSERT INTO agent_leases(id,owner,expires_at,value)
 SELECT ?,?,?,? WHERE EXISTS(SELECT 1 FROM agent_leases WHERE id=?) OR (
 (SELECT count(*) FROM agent_leases WHERE owner=?)<? AND (SELECT count(*) FROM agent_leases)<?)
 ON CONFLICT(id) DO UPDATE SET expires_at=max(agent_leases.expires_at,excluded.expires_at),
 value=CASE WHEN agent_leases.expires_at<=excluded.expires_at
 THEN json_set(excluded.value,'$.Started',json_extract(agent_leases.value,'$.Started'))
 ELSE agent_leases.value END`, key, lease.Label.Owner, expires, encode(lease), key,
			lease.Label.Owner, agentLeaseUplinkLimit, stateport.IssueSessionLimit)
		if err != nil {
			return databaseError(err)
		}
		count, err := result.RowsAffected()
		accepted = count == 1
		return databaseError(err)
	})
	return accepted && err == nil, err
}

func (s *Store) RenewAgentLease(ctx context.Context, renewal stateport.AgentLeaseRenewal) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		expires := renewal.Action.At.Add(stateport.AgentLeaseTTL).UnixNano()
		_, err := tx.ExecContext(ctx, `UPDATE agent_leases
 SET expires_at=?, value=json_set(value,'$.Action',json(?),'$.Scope',json(?))
 WHERE id=? AND expires_at>? AND expires_at<=?`, expires, encode(renewal.Action), encode(renewal.Scope),
			renewal.Key, renewal.Action.At.UnixNano(), expires)
		return databaseError(err)
	})
}

func (s *Store) EndAgentLease(ctx context.Context, key string) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE id=?`, key)
		return databaseError(err)
	})
}

func (s *Store) LiveAgentLeases(ctx context.Context, now time.Time) ([]stateport.AgentLeaseObservation, error) {
	rows, err := s.readers.QueryContext(ctx, `SELECT l.id,l.value,coalesce(i.upstream,''),coalesce(i.repo,'')
 FROM agent_leases l LEFT JOIN issues i ON i.id=json_extract(l.value,'$.Issue') WHERE l.expires_at>?`, now.UnixNano())
	if err != nil {
		return nil, databaseError(err)
	}
	var out []stateport.AgentLeaseObservation
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var lease stateport.AgentLeaseObservation
		var raw string
		if err := rows.Scan(&lease.Key, &raw, &lease.Upstream, &lease.Repo); err != nil {
			return databaseError(err)
		}
		if err := json.Unmarshal([]byte(raw), &lease.AgentLease); err != nil {
			return databaseError(err)
		}
		out = append(out, lease)
		return nil
	})
	return out, err
}
