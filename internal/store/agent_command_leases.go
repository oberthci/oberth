package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) CommandAgentLease(ctx context.Context, requested stateport.AgentLease, member string, create bool) (stateport.AgentLease, error) {
	var lease stateport.AgentLease
	err := s.observe(ctx, func(tx *sql.Tx) error {
		now := requested.Action.At
		var err error
		lease, err = readCommandLease(ctx, tx, requested.Key, now)
		if err != nil {
			return err
		}
		if !slices.Equal(lease.Scope, requested.Scope) || len(lease.Members) == 0 {
			lease = requested
			lease.Members = map[string]time.Time{}
		}
		if !create && lease.Members[member].IsZero() {
			return refuse(forbidden, nil)
		}
		if expiry := now.Add(stateport.AgentLeaseTTL); expiry.After(lease.Members[member]) {
			lease.Members[member] = expiry
		}
		if !now.Before(lease.Action.At) {
			lease.Action = requested.Action
		}
		if _, err = tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE expires_at<=?`, now.UnixNano()); err != nil {
			return databaseError(err)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO agent_leases(id,owner,expires_at,value,bridge_id,token_digest) VALUES(?,?,?,?,'',NULL)
 ON CONFLICT(id) DO UPDATE SET value=excluded.value,expires_at=excluded.expires_at`, lease.Key, lease.Label.Owner, latestCommandLease(lease), encode(lease))
		return databaseError(err)
	})
	lease.Members = nil
	return lease, err
}

type commandLeaseReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func readCommandLease(ctx context.Context, tx commandLeaseReader, key string, now time.Time) (stateport.AgentLease, error) {
	lease := stateport.AgentLease{Key: key}
	var raw []byte
	err := tx.QueryRowContext(ctx, `SELECT value FROM agent_leases WHERE id=? AND token_digest IS NULL AND expires_at>?`, key, now.UnixNano()).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return lease, nil
	}
	if err != nil {
		return lease, databaseError(err)
	}
	if err = json.Unmarshal(raw, &lease); err != nil {
		return lease, databaseError(err)
	}
	for member, expires := range lease.Members {
		if !expires.After(now) {
			delete(lease.Members, member)
		}
	}
	return lease, nil
}

func (s *Store) CommandAgentLeaseLive(ctx context.Context, lease stateport.AgentLease, member string, now time.Time) bool {
	current, err := readCommandLease(ctx, s.readers, lease.Key, now)
	return err == nil && current.ID == lease.ID && !current.Members[member].IsZero()
}

func latestCommandLease(lease stateport.AgentLease) int64 {
	var latest int64
	for _, expires := range lease.Members {
		latest = max(latest, expires.UnixNano())
	}
	return latest
}

func (s *Store) EndCommandAgentLease(ctx context.Context, key, member string, now time.Time) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		lease, err := readCommandLease(ctx, tx, key, now)
		if err != nil || lease.Members[member].IsZero() {
			return err
		}
		delete(lease.Members, member)
		if len(lease.Members) == 0 {
			_, err = tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE id=?`, key)
		} else {
			_, err = tx.ExecContext(ctx, `UPDATE agent_leases SET expires_at=?,value=? WHERE id=?`, latestCommandLease(lease), encode(lease), key)
		}
		return databaseError(err)
	})
}
