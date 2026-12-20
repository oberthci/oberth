package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/runtimeconfig"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) InsertObservation(ctx context.Context, v stateport.ObservationRecord) error {
	if v.ID == "" || v.Owner == "" || len(v.State)+len(v.Result) > 16*1024*1024 {
		return refuse(invalid, nil)
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `DELETE FROM observations WHERE id IN (`+observationExpiredOwnerQuery+`)`, v.Owner, s.options.Clock().UTC().Format(timestampFormat))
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
	now := s.options.Clock().UTC().Format(timestampFormat)
	if err := tx.QueryRowContext(ctx, observationUsageQuery, v.Owner, now).Scan(&retained, &active); err != nil {
		return databaseError(err)
	}
	if v.Status == "working" && active >= runtimeconfig.ObservationsPerIdentity {
		return refuse(observationIdentity, nil)
	}
	limit := *s.options.RetainedObservationsPerIdentity
	if retained >= limit {
		// Pruning is bounded. Only an expired backlog can make the stored total
		// overstate live usage; count that indexed range, never retained results.
		var expired int
		if err := tx.QueryRowContext(ctx, observationExpiredCountQuery, v.Owner, now).Scan(&expired); err != nil {
			return databaseError(err)
		}
		retained -= expired
	}
	if retained >= limit {
		// Enough Tasks must expire to bring usage below the configured limit.
		var next string
		if err := tx.QueryRowContext(ctx, `SELECT expires FROM observations WHERE owner=? AND expires>? ORDER BY expires LIMIT 1 OFFSET ?`, v.Owner, now, retained-limit).Scan(&next); err != nil {
			return databaseError(err)
		}
		expires, err := time.Parse(timestampFormat, next)
		if err != nil {
			return undecodable(observationRecord, err)
		}
		return s.observationRetentionRefusal(retained, limit, expires)
	}
	// An unfiltered COUNT uses SQLite's index Count, without a row-by-row scan.
	if err := tx.QueryRowContext(ctx, observationCountQuery).Scan(&retained); err != nil {
		return databaseError(err)
	}
	if retained >= limit*s.options.Capacity.ConcurrentRuns {
		return s.evictObservation(ctx, tx, retained, limit*s.options.Capacity.ConcurrentRuns)
	}
	return nil
}

const observationUsageQuery = `SELECT
 coalesce((SELECT retained FROM observation_owners WHERE owner=?1),0),
 (SELECT count(*) FROM observations WHERE owner=?1 AND status='working' AND expires>?2)`

const observationExpiredOwnerQuery = `SELECT id FROM observations WHERE owner=? AND expires<=? LIMIT 1024`

const observationExpiredCountQuery = `SELECT count(*) FROM observations WHERE owner=? AND expires<=?`

const observationCountQuery = `SELECT count(*) FROM observations`

// Expired Tasks and terminal Tasks finished at least an hour ago are eligible.
// Unexpired working Tasks need settlement; a fresh result keeps its promised hour.
func (s *Store) evictObservation(ctx context.Context, tx *sql.Tx, used, limit int) error {
	now := s.options.Clock().UTC()
	settled := now.Add(-time.Hour).Format(time.RFC3339Nano)
	result, err := tx.ExecContext(ctx, `DELETE FROM observations WHERE id=(
 SELECT id FROM observations
 WHERE owner=(SELECT owner FROM observations GROUP BY owner
  HAVING sum(expires<=?2 OR (status IN ('completed','cancelled','failed') AND julianday(json_extract(value,'$.Updated'))<=julianday(?1)))>0
  ORDER BY count(*) DESC,owner LIMIT 1)
 AND (expires<=?2 OR (status IN ('completed','cancelled','failed')
 AND julianday(json_extract(value,'$.Updated'))<=julianday(?1)))
 ORDER BY json_extract(value,'$.Created'),id LIMIT 1)`, settled, now.Format(timestampFormat))
	if err != nil {
		return databaseError(err)
	}
	deleted, err := result.RowsAffected()
	if err != nil {
		return databaseError(err)
	}
	if deleted == 0 {
		// A global slot can open at expiry or when a finished Task has kept its hour.
		var next int64
		if err := tx.QueryRowContext(ctx, `SELECT min(CASE WHEN status IN ('completed','cancelled','failed')
 THEN min(unixepoch(expires),unixepoch(json_extract(value,'$.Updated'))+3600)
 ELSE unixepoch(expires) END) FROM observations`).Scan(&next); err != nil {
			return databaseError(err)
		}
		expires := time.Unix(next, 0)
		return s.observationRetentionRefusal(used, limit, expires)
	}
	return nil
}

func (s *Store) observationRetentionRefusal(used, limit int, next time.Time) error {
	code, reason, remedy := message(observationRetention)
	minutes := max(0, int(math.Ceil(next.Sub(s.options.Clock()).Minutes())))
	return publicerr.New(code, reason, fmt.Sprintf(remedy, used, limit, minutes), nil)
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
	return v, decodeObservation(raw, &v)
}

func decodeObservation(raw string, v *stateport.ObservationRecord) error {
	if err := json.Unmarshal([]byte(raw), v); err != nil {
		return undecodable(observationRecord, err)
	}
	return nil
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
		if err := decodeObservation(raw, &v); err != nil {
			return nil, err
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
	return v, decodeObservation(raw, &v)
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
		if err == nil && saved && v.Status != "working" {
			s.noteChange(stateport.Change{Observation: v.ID})
		}
		return databaseError(err)
	})
	return saved, err
}
