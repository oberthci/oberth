package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) LoadIssueSessions(ctx context.Context) (map[string]stateport.IssueSessionRecord, error) {
	rows, err := s.readers.QueryContext(ctx, `SELECT id,value FROM issue_sessions LIMIT ?`, stateport.IssueSessionLimit+1)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := map[string]stateport.IssueSessionRecord{}
	for rows.Next() {
		var key, raw string
		var v stateport.IssueSessionRecord
		if err := rows.Scan(&key, &raw); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, databaseError(err)
		}
		out[key] = v
	}
	if err := rows.Err(); err != nil {
		return nil, databaseError(err)
	}
	if len(out) > stateport.IssueSessionLimit {
		return nil, refuse(invalid, nil)
	}
	if err := rows.Close(); err != nil {
		return nil, databaseError(err)
	}
	if err := s.recoverIssueSessionActivity(ctx, out); err != nil {
		return nil, err
	}
	return out, nil
}

// Boundary-only persistence loses read-only traffic at a crash. Recover only
// durable renewal evidence, never a startup grace period or live-run heartbeat.
// After recovery, the idle bound is max(saved Last, latest renewal) + one hour;
// unknown later reads cannot keep a run-backed claim alive beyond that bound.
func (s *Store) recoverIssueSessionActivity(ctx context.Context, sessions map[string]stateport.IssueSessionRecord) error {
	if len(sessions) == 0 {
		return nil
	}
	// The bounded session map supplies the indexed label lookups. Stream matching
	// lease timestamps so recovery memory stays bounded even for large claim sets.
	rows, err := s.readers.QueryContext(ctx, `SELECT k.key,json_extract(l.value,'$.expires_at')
 FROM json_each(?) k CROSS JOIN issue_leases l INDEXED BY issue_lease_session
 ON l.agent=json_extract(k.value,'$.Label.Agent') AND l.host=json_extract(k.value,'$.Label.Host') AND l.released=0 AND l.observed=1
 WHERE json_extract(k.value,'$.Ended') IS NULL AND json_extract(l.value,'$.ended_at') IS NULL
 AND json_extract(l.value,'$.owner')=json_extract(k.value,'$.Label.Owner')
 AND json_extract(l.value,'$.lease_session')=json_extract(k.value,'$.Ref')`, encode(sessions))
	if err != nil {
		return databaseError(err)
	}
	return deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var key, raw string
		if err := rows.Scan(&key, &raw); err != nil {
			return databaseError(err)
		}
		expires, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return databaseError(err)
		}
		v := sessions[key]
		if renewed := expires.Add(-model.IssueLeaseDuration); renewed.After(v.Last) {
			v.Last = renewed
			sessions[key] = v
		}
		return nil
	})
}

func (s *Store) SaveIssueSession(ctx context.Context, key string, v stateport.IssueSessionRecord, forgotten []string) error {
	if key == "" || v.Ref == "" || len(forgotten) > stateport.IssueSessionLimit {
		return refuse(invalid, nil)
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		if err := retainSessionEnds(ctx, tx, append(forgotten, key), v); err != nil {
			return err
		}
		for _, old := range forgotten {
			if _, err := tx.ExecContext(ctx, `DELETE FROM issue_sessions WHERE id=?`, old); err != nil {
				return databaseError(err)
			}
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO issue_sessions(id,value) VALUES(?,?) ON CONFLICT(id) DO UPDATE SET value=excluded.value`, key, encode(v)); err != nil {
			return databaseError(err)
		}
		var count int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM issue_sessions`).Scan(&count); err != nil {
			return databaseError(err)
		}
		if count > stateport.IssueSessionLimit {
			return refuse(invalid, nil)
		}
		return nil
	})
}

// Keep closed and retired generation ends on their leases. This changes neither
// authored issue facts nor lease event history.
func retainSessionEnds(ctx context.Context, tx *sql.Tx, keys []string, current stateport.IssueSessionRecord) error {
	rows, err := tx.QueryContext(ctx, `SELECT value FROM issue_sessions WHERE id IN (SELECT value FROM json_each(?)) AND json_extract(value,'$.Ref')!=?`, encode(keys), current.Ref)
	if err != nil {
		return databaseError(err)
	}
	ends := map[string]string{}
	if current.Ended != nil {
		ends[current.Ref] = current.Ended.UTC().Format(time.RFC3339Nano)
	}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var raw string
		var old stateport.IssueSessionRecord
		if err := rows.Scan(&raw); err != nil {
			return databaseError(err)
		}
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return databaseError(err)
		}
		lock := model.IssueLock{SessionRef: old.Ref, EndedAt: old.Ended}
		stateport.ObserveIssueSession(ctx, &lock)
		end := old.Last.Add(model.IssueLeaseDuration)
		if lock.EndedAt != nil {
			end = *lock.EndedAt
		}
		ends[old.Ref] = end.UTC().Format(time.RFC3339Nano)
		return nil
	})
	if err != nil || len(ends) == 0 {
		return err
	}
	// Reclaiming several sessions still visits lease metadata only once.
	raw := encode(ends)
	_, err = tx.ExecContext(ctx, `UPDATE issue_leases SET value=json_set(value,'$.ended_at',(SELECT value FROM json_each(?) WHERE key=json_extract(issue_leases.value,'$.lease_session'))) WHERE json_extract(value,'$.ended_at') IS NULL AND json_extract(value,'$.lease_session') IN (SELECT key FROM json_each(?))`, raw, raw)
	return databaseError(err)
}
