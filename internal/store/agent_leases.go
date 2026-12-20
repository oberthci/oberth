package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

const agentLeaseColumns = `
CREATE TABLE agent_leases (
 id TEXT PRIMARY KEY,
 owner TEXT NOT NULL,
 expires_at INTEGER NOT NULL,
 value TEXT NOT NULL`

const agentLeaseSchema = agentLeaseColumns + `
);
`

const scopedAgentLeaseSchema = agentLeaseColumns + `,
 bridge_id TEXT NOT NULL,
 token_digest TEXT UNIQUE
);
`

func migrateAgentLeases(ctx context.Context, tx *sql.Tx) error {
	_, err := tx.ExecContext(ctx, agentLeaseSchema)
	return err
}

func migrateScopedAgentLeases(ctx context.Context, tx *sql.Tx) error {
	// S1 bookings are transient and never had credentials.
	if _, err := tx.ExecContext(ctx, `DROP TABLE agent_leases`); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, scopedAgentLeaseSchema)
	return err
}

func (s *Store) BookAgentLease(ctx context.Context, key string, lease stateport.AgentLease, parentDigest string) (bool, error) {
	var accepted bool
	err := s.observe(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE expires_at<=?`, lease.Action.At.UnixNano()); err != nil {
			return databaseError(err)
		}
		expires := agentLeaseExpiry(lease, lease.Action.At)
		pool := agentLeasePool(lease.Source)
		result, err := tx.ExecContext(ctx, `INSERT INTO agent_leases(id,owner,expires_at,value,bridge_id,token_digest)
 SELECT ?,?,?,?,?,nullif(?,'') WHERE
 (?='' OR EXISTS(SELECT 1 FROM agent_leases WHERE id=? AND token_digest=? AND bridge_id='' AND expires_at>?)) AND (
 EXISTS(SELECT 1 FROM agent_leases WHERE id=?) OR
 ((SELECT count(*) FROM agent_leases WHERE owner=? AND `+agentLeasePoolSQL+`=?)<? AND
  (SELECT count(*) FROM agent_leases WHERE `+agentLeasePoolSQL+`=?)<?))
 ON CONFLICT(id) DO UPDATE SET value=excluded.value, token_digest=excluded.token_digest, expires_at=excluded.expires_at`,
			key, lease.Label.Owner, expires, encode(lease), lease.Bridge, lease.TokenDigest,
			lease.Bridge, lease.Bridge, parentDigest, lease.Action.At.UnixNano(), key, lease.Label.Owner, pool,
			stateport.AgentLeaseUplinkLimit, pool, stateport.IssueSessionLimit)
		if err != nil {
			return databaseError(err)
		}
		count, err := result.RowsAffected()
		accepted = count == 1
		if err != nil || !accepted {
			return databaseError(err)
		}
		if lease.Bridge == "" {
			_, err = tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE bridge_id=?`, key)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE agent_leases SET expires_at=max(expires_at,?) WHERE id=?`, expires, lease.Bridge)
		}
		return databaseError(err)
	})
	return accepted && err == nil, err
}

const agentLeasePoolSQL = `CASE json_extract(value,'$.Source') WHEN 'git' THEN 'git' WHEN 'cli' THEN 'cli' ELSE 'bridge' END`

func agentLeasePool(source string) string {
	switch source {
	case "git", "cli":
		return source
	default:
		return "bridge"
	}
}

func agentLeaseExpiry(lease stateport.AgentLease, at time.Time) int64 {
	expires := at.Add(stateport.AgentLeaseTTL)
	if lease.KeepUntil.After(expires) {
		expires = lease.KeepUntil
	}
	return expires.UnixNano()
}

func (s *Store) AgentLeaseByToken(ctx context.Context, digest string, now time.Time) (stateport.AgentLease, error) {
	var lease stateport.AgentLease
	var raw string
	err := s.readers.QueryRowContext(ctx, `SELECT l.id,l.bridge_id,l.value FROM agent_leases l
 WHERE l.token_digest=? AND l.expires_at>? AND (l.bridge_id='' OR EXISTS(
 SELECT 1 FROM agent_leases b WHERE b.id=l.bridge_id AND b.expires_at>?))`, digest, now.UnixNano(), now.UnixNano()).
		Scan(&lease.Key, &lease.Bridge, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return lease, refuse(forbidden, nil)
	}
	if err != nil {
		return lease, databaseError(err)
	}
	lease.TokenDigest = digest
	return lease, databaseError(json.Unmarshal([]byte(raw), &lease))
}

func (s *Store) RenewAgentLease(ctx context.Context, lease stateport.AgentLease, action model.AgentAction) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		now, expires := action.At.UnixNano(), agentLeaseExpiry(lease, action.At)
		result, err := tx.ExecContext(ctx, `UPDATE agent_leases SET expires_at=max(expires_at,?),
 value=CASE WHEN expires_at<=? THEN json_set(value,'$.Action',json(?)) ELSE value END
 WHERE id=? AND token_digest=? AND expires_at>? AND (bridge_id='' OR EXISTS(
 SELECT 1 FROM agent_leases b WHERE b.id=agent_leases.bridge_id AND b.expires_at>?))`,
			expires, expires, encode(action), lease.Key, lease.TokenDigest, now, now)
		if err != nil {
			return databaseError(err)
		}
		count, err := result.RowsAffected()
		if err != nil {
			return databaseError(err)
		}
		if count != 1 {
			return refuse(forbidden, nil)
		}
		if lease.Bridge != "" {
			_, err = tx.ExecContext(ctx, `UPDATE agent_leases SET expires_at=max(expires_at,?) WHERE id=?`, expires, lease.Bridge)
		}
		return databaseError(err)
	})
}

func (s *Store) EndAgentLease(ctx context.Context, lease stateport.AgentLease) (bool, error) {
	var ended bool
	err := s.observe(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `WITH closing AS MATERIALIZED (SELECT id FROM agent_leases WHERE id=? AND token_digest=?)
 DELETE FROM agent_leases WHERE id IN closing OR bridge_id IN closing`, lease.Key, lease.TokenDigest)
		if err != nil {
			return databaseError(err)
		}
		count, err := result.RowsAffected()
		ended = count != 0
		return databaseError(err)
	})
	return ended && err == nil, err
}

func (s *Store) RecordLeaseRunRead(ctx context.Context, owner, action, run string) error {
	m, err := actionMutation(model.AuditAction{Actor: owner, Action: action, ResourceType: "run", ResourceID: run})
	if err != nil {
		return err
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		return s.writeAudit(ctx, tx, m, false)
	})
}

func (s *Store) LiveAgentLeases(ctx context.Context, now time.Time) ([]stateport.AgentLeaseObservation, error) {
	rows, err := s.readers.QueryContext(ctx, `SELECT l.id,l.bridge_id,json_remove(l.value,'$.Members'),coalesce(i.upstream,''),coalesce(i.repo,''),
 min(l.expires_at,coalesce(b.expires_at,l.expires_at))
 FROM agent_leases l LEFT JOIN agent_leases b ON l.bridge_id<>'' AND b.id=l.bridge_id
 LEFT JOIN issues i ON i.id=json_extract(l.value,'$.Issue') WHERE l.expires_at>?
 AND (l.bridge_id='' OR b.expires_at>?)`, now.UnixNano(), now.UnixNano())
	if err != nil {
		return nil, databaseError(err)
	}
	var out []stateport.AgentLeaseObservation
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var lease stateport.AgentLeaseObservation
		var raw string
		var expiry int64
		if err := rows.Scan(&lease.Key, &lease.Bridge, &raw, &lease.Upstream, &lease.Repo, &expiry); err != nil {
			return databaseError(err)
		}
		if err := json.Unmarshal([]byte(raw), &lease.AgentLease); err != nil {
			return databaseError(err)
		}
		lease.ExpiresAt = time.Unix(0, expiry)
		out = append(out, lease)
		return nil
	})
	return out, err
}
