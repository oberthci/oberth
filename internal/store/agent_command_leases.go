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

// A command that polls writes its row at most once in this time.
const commandLeaseRenewal = time.Minute

func (s *Store) CommandAgentLease(ctx context.Context, requested stateport.AgentLease, member string, busy func(string) bool) (stateport.AgentLease, error) {
	now := requested.Action.At
	lease, err := readCommandLease(ctx, s.readers, requested.Key, now)
	if err == nil && slices.Equal(lease.Scope, requested.Scope) && lease.Action.Operation == requested.Action.Operation &&
		lease.Members[member].After(now.Add(stateport.AgentLeaseTTL-commandLeaseRenewal)) {
		lease.Members = nil
		return lease, nil
	}
	err = s.observe(ctx, func(tx *sql.Tx) error {
		lease, err = saveCommandLease(ctx, tx, requested, commandMember{member, busy})
		return err
	})
	lease.Members = nil
	return lease, err
}

type commandMember struct {
	name string
	busy func(string) bool
}

func saveCommandLease(ctx context.Context, tx *sql.Tx, requested stateport.AgentLease, member commandMember) (stateport.AgentLease, error) {
	now := requested.Action.At
	if _, err := tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE expires_at<=?`, now.UnixNano()); err != nil {
		return stateport.AgentLease{}, databaseError(err)
	}
	lease, err := readCommandLease(ctx, tx, requested.Key, now)
	if err != nil {
		return lease, err
	}
	if lease.ID == "" {
		room, err := commandLeaseRoom(ctx, tx, requested.Label.Owner, member.busy)
		if err != nil || !room {
			return lease, err
		}
	}
	if !slices.Equal(lease.Scope, requested.Scope) || len(lease.Members) == 0 {
		lease = requested
		lease.Members = map[string]time.Time{}
	}
	addCommandMember(lease.Members, member.name, now.Add(stateport.AgentLeaseTTL))
	if !now.Before(lease.Action.At) {
		lease.Action = requested.Action
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO agent_leases(id,owner,expires_at,value,bridge_id,token_digest) VALUES(?,?,?,?,'',NULL)
 ON CONFLICT(id) DO UPDATE SET value=excluded.value,expires_at=excluded.expires_at`, lease.Key, lease.Label.Owner, latestCommandLease(lease), encode(lease))
	return lease, databaseError(err)
}

// The caller already dropped ended and expired members. Beyond the limit the one
// unused for longest goes, and its command books again on its next request.
func addCommandMember(members map[string]time.Time, member string, expires time.Time) {
	if expires.After(members[member]) {
		members[member] = expires
	}
	for len(members) > stateport.AgentLeaseUplinkLimit {
		var oldest string
		for name, at := range members {
			if name != member && (oldest == "" || at.Before(members[oldest])) {
				oldest = name
			}
		}
		delete(members, oldest)
	}
}

// commandLeaseRoom removes the least recently used rows without a live request
// until the owner has room for one more, and removes nothing when it cannot.
func commandLeaseRoom(ctx context.Context, tx *sql.Tx, owner string, busy func(string) bool) (bool, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM agent_leases WHERE owner=? AND `+agentLeasePoolSQL+`='cli' ORDER BY expires_at`, owner)
	if err != nil {
		return false, databaseError(err)
	}
	var idle []string
	var count int
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var key string
		if err := rows.Scan(&key); err != nil {
			return databaseError(err)
		}
		count++
		if !busy(key) {
			idle = append(idle, key)
		}
		return nil
	})
	surplus := count + 1 - stateport.AgentLeaseUplinkLimit
	if err != nil || surplus > len(idle) {
		return false, err
	}
	for _, key := range idle[:max(0, surplus)] {
		if _, err := tx.ExecContext(ctx, `DELETE FROM agent_leases WHERE id=?`, key); err != nil {
			return false, databaseError(err)
		}
	}
	return true, nil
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
