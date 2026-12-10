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
	return out, nil
}

func (s *Store) SaveIssueSession(ctx context.Context, key string, v stateport.IssueSessionRecord, forgotten []string) error {
	if key == "" || v.Ref == "" || len(forgotten) > stateport.IssueSessionLimit {
		return refuse(invalid, nil)
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		if err := retainRetiredSessionEnds(ctx, tx, append(forgotten, key), v.Ref); err != nil {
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

// Keep known ends on the leases that need them before bounded session records
// disappear. This changes neither authored issue facts nor lease event history.
func retainRetiredSessionEnds(ctx context.Context, tx *sql.Tx, keys []string, ref string) error {
	rows, err := tx.QueryContext(ctx, `SELECT value FROM issue_sessions WHERE id IN (SELECT value FROM json_each(?)) AND json_extract(value,'$.Ref')!=?`, encode(keys), ref)
	if err != nil {
		return databaseError(err)
	}
	ends := map[string]string{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var raw string
		var old stateport.IssueSessionRecord
		if err := rows.Scan(&raw); err != nil {
			return databaseError(err)
		}
		if err := json.Unmarshal([]byte(raw), &old); err != nil {
			return databaseError(err)
		}
		end := old.Last.Add(model.IssueLeaseDuration)
		if old.Ended != nil {
			end = *old.Ended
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
