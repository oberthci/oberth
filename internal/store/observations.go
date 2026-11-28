package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

const observationSchema = `
CREATE TABLE observations(
 id TEXT PRIMARY KEY,
 owner TEXT NOT NULL,
 status TEXT NOT NULL,
 deadline TEXT NOT NULL,
 expires TEXT NOT NULL,
 revision INTEGER NOT NULL,
 value TEXT NOT NULL
);
CREATE INDEX observation_owner ON observations(owner,status,deadline);
CREATE INDEX observation_expiry ON observations(expires);
`

func (s *Store) InsertObservation(ctx context.Context, v stateport.ObservationRecord) error {
	if v.ID == "" || v.Owner == "" || len(v.State)+len(v.Result) > 16*1024*1024 {
		return refuse(invalid, nil)
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM observations WHERE id IN (SELECT id FROM observations WHERE owner=? AND expires<=? LIMIT 1024)`, v.Owner, s.options.Clock().UTC().Format(timestampFormat))
		if err != nil {
			return databaseError(err)
		}
		var active, retained int
		if _, err := tx.ExecContext(ctx, `DELETE FROM observations WHERE id IN (SELECT id FROM observations WHERE expires<=? LIMIT 1024)`, s.options.Clock().UTC().Format(timestampFormat)); err != nil {
			return databaseError(err)
		}
		if err := tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(status='working'),0) FROM observations WHERE owner=?`, v.Owner).Scan(&retained, &active); err != nil {
			return databaseError(err)
		}
		if active >= 64 || retained >= 1024 {
			return publicerr.New(publicerr.Unavailable, "Observation quota reached.", "Cancel an unused observation or wait for retained results to expire.", nil)
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO observations VALUES(?,?,?,?,?,?,?)`, v.ID, v.Owner, v.Status, v.Deadline.UTC().Format(timestampFormat), v.Expires.UTC().Format(timestampFormat), v.Revision, encode(v))
		return databaseError(err)
	})
}

func (s *Store) Observation(ctx context.Context, owner, id string) (stateport.ObservationRecord, error) {
	var v stateport.ObservationRecord
	var raw string
	err := s.readers.QueryRowContext(ctx, `SELECT value FROM observations WHERE owner=? AND id=? AND expires>?`, owner, id, s.options.Clock().UTC().Format(timestampFormat)).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, publicerr.New(publicerr.InvalidInput, "Observation is unavailable or expired.", "Read the target's current state and attach a new observation.", nil)
	}
	if err != nil {
		return v, databaseError(err)
	}
	return v, databaseError(json.Unmarshal([]byte(raw), &v))
}

func (s *Store) OverdueObservations(ctx context.Context, owner string, now time.Time) ([]stateport.ObservationRecord, error) {
	rows, err := s.readers.QueryContext(ctx, `SELECT value FROM observations WHERE owner=? AND status='working' AND deadline<=? AND expires>? LIMIT 64`, owner, now.UTC().Format(timestampFormat), now.UTC().Format(timestampFormat))
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	out := []stateport.ObservationRecord{}
	for rows.Next() {
		var raw string
		var v stateport.ObservationRecord
		if err := rows.Scan(&raw); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			return nil, databaseError(err)
		}
		out = append(out, v)
	}
	return out, databaseError(rows.Err())
}

// A continuation may recover an expired predecessor only after owner checks.
func (s *Store) PredecessorObservation(ctx context.Context, owner, id string) (stateport.ObservationRecord, error) {
	var v stateport.ObservationRecord
	var raw, actualOwner string
	err := s.readers.QueryRowContext(ctx, `SELECT owner,value FROM observations WHERE id=?`, id).Scan(&actualOwner, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, publicerr.New(publicerr.NotFound, "Observation is unavailable or expired.", "Read the target's current state and attach a new observation.", nil)
	}
	if err != nil {
		return v, databaseError(err)
	}
	if owner != actualOwner {
		return v, publicerr.New(publicerr.Forbidden, "Observation is unavailable or expired.", "Read the target's current state and attach a new observation.", nil)
	}
	return v, databaseError(json.Unmarshal([]byte(raw), &v))
}

// SaveObservation is the single terminal winner, shared by completion and cancel.
func (s *Store) SaveObservation(ctx context.Context, v stateport.ObservationRecord, revision int64) (bool, error) {
	if len(v.State)+len(v.Result) > 16*1024*1024 {
		return false, refuse(invalid, nil)
	}
	var saved bool
	err := s.observe(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE observations SET status=?,revision=?,expires=?,value=? WHERE id=? AND owner=? AND revision=? AND status='working' AND expires>?`, v.Status, v.Revision, v.Expires.UTC().Format(timestampFormat), encode(v), v.ID, v.Owner, revision, s.options.Clock().UTC().Format(timestampFormat))
		if err != nil {
			return databaseError(err)
		}
		count, err := result.RowsAffected()
		saved = count == 1
		return databaseError(err)
	})
	return saved, err
}
