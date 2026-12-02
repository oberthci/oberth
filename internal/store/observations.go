package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runtimeconfig"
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
		if _, err := tx.ExecContext(ctx, `DELETE FROM observations WHERE id IN (SELECT id FROM observations WHERE expires<=? LIMIT 1024)`, s.options.Clock().UTC().Format(timestampFormat)); err != nil {
			return databaseError(err)
		}
		if err := s.observationRoom(ctx, tx, v); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO observations VALUES(?,?,?,?,?,?,?)`, v.ID, v.Owner, v.Status, v.Deadline.UTC().Format(timestampFormat), v.Expires.UTC().Format(timestampFormat), v.Revision, encode(v))
		return databaseError(err)
	})
}

// Check both shares in the insertion transaction; concurrent callers cannot oversubscribe.
func (s *Store) observationRoom(ctx context.Context, tx *sql.Tx, v stateport.ObservationRecord) error {
	var active, retained int
	if err := tx.QueryRowContext(ctx, `SELECT count(*),coalesce(sum(status='working'),0) FROM observations WHERE owner=? AND expires>?`, v.Owner, s.options.Clock().UTC().Format(timestampFormat)).Scan(&retained, &active); err != nil {
		return databaseError(err)
	}
	if v.Status == "working" && active >= runtimeconfig.ObservationsPerIdentity {
		return refuse(observationIdentity, nil)
	}
	if retained >= runtimeconfig.RetainedObservationsPerIdentity {
		return refuse(observationRetention, nil)
	}
	// An unfiltered COUNT uses SQLite's index Count, without a row-by-row scan.
	if err := tx.QueryRowContext(ctx, observationCountQuery).Scan(&retained); err != nil {
		return databaseError(err)
	}
	if retained >= runtimeconfig.RetainedObservationsPerIdentity*s.options.Capacity.ConcurrentRuns {
		return s.evictObservation(ctx, tx)
	}
	return nil
}

const observationCountQuery = `SELECT count(*) FROM observations`

// Only terminal Tasks finished at least an hour ago are eligible: overdue working
// Tasks still need settlement, and a fresh result keeps its promised hour.
func (s *Store) evictObservation(ctx context.Context, tx *sql.Tx) error {
	settled := s.options.Clock().UTC().Add(-time.Hour).Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `DELETE FROM observations WHERE id=(
 SELECT id FROM observations
 WHERE owner=(SELECT owner FROM observations GROUP BY owner
  HAVING sum(status IN ('completed','cancelled','failed') AND julianday(json_extract(value,'$.Updated'))<=julianday(?1))>0
  ORDER BY count(*) DESC,owner LIMIT 1)
 AND status IN ('completed','cancelled','failed')
 AND julianday(json_extract(value,'$.Updated'))<=julianday(?1)
 ORDER BY json_extract(value,'$.Created'),id LIMIT 1)`, settled)
	if err != nil {
		return databaseError(err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return databaseError(err)
	}
	if deleted == 0 {
		return refuse(observationRetention, nil)
	}
	return nil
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
	var raw string
	err := s.readers.QueryRowContext(ctx, `SELECT value FROM observations WHERE owner=? AND id=?`, owner, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return v, publicerr.New(publicerr.NotFound, "Observation is unavailable or expired.", "Read the target's current state and attach a new observation.", nil)
	}
	if err != nil {
		return v, databaseError(err)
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
