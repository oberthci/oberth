package store

import (
	"context"
	"database/sql"
	"encoding/json"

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
