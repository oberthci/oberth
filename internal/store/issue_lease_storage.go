package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// migrateIssueLeases copies operational metadata in restartable bounded batches.
// Authored records and the immutable lease event history are never rewritten.
func migrateIssueLeases(ctx context.Context, db *sql.DB) error {
	var after int64
	for {
		tx, err := db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		next, n, err := copyIssueLeases(ctx, tx, after)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		if err = tx.Commit(); err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		after = next
	}
}
func copyIssueLeases(ctx context.Context, tx *sql.Tx, after int64) (int64, int, error) {
	rows, err := tx.QueryContext(ctx, `SELECT id,CASE WHEN json_valid(value) THEN coalesce(json_extract(value,'$.lock'),json_extract(value,'$.last_worker')) END,state,CASE WHEN json_valid(value) THEN json_extract(value,'$.work_status') END FROM issues WHERE id>? ORDER BY id LIMIT 64`, after)
	if err != nil {
		return after, 0, err
	}
	type record struct {
		id     int64
		raw    sql.NullString
		state  model.IssueState
		status sql.NullString
	}
	records := []record{}
	err = deliveryRows(rows, nil, func(rows *sql.Rows) error {
		var r record
		if e := rows.Scan(&r.id, &r.raw, &r.state, &r.status); e != nil {
			return e
		}
		records = append(records, r)
		return nil
	})
	if err != nil {
		return after, 0, err
	}
	for _, r := range records {
		after = r.id
		if !r.raw.Valid {
			continue
		}
		var lock model.IssueLock
		if err = json.Unmarshal([]byte(r.raw.String), &lock); err != nil {
			return after, 0, err
		}
		if lock.Agent == "" {
			lock.Agent = lock.Owner
		}
		lock.Migrated = true
		// A schema-18 lock is history and never joins a lease session.
		if lock.EndedAt == nil {
			end := lock.ExpiresAt
			if end.Before(lock.AcquiredAt) {
				end = lock.AcquiredAt
			}
			lock.EndedAt = &end
		}
		_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,1,?)`, r.id, encode(lock), observeIssueLease(r.state, model.IssueWorkStatus(r.status.String), true))
		if err != nil {
			return after, 0, err
		}
	}
	return after, len(records), nil
}

func readIssueLease(ctx context.Context, tx *sql.Tx, v *model.Issue) error {
	var raw sql.NullString
	var released bool
	err := tx.QueryRowContext(ctx, `SELECT value,released FROM issue_leases WHERE issue_id=?`, v.ID).Scan(&raw, &released)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return databaseError(err)
	}
	return decodeIssueLease(v, raw, released)
}

func decodeIssueLease(v *model.Issue, raw sql.NullString, released bool) error {
	v.Lock, v.LastWorker = nil, nil
	if !raw.Valid {
		return nil
	}
	var lock model.IssueLock
	if err := json.Unmarshal([]byte(raw.String), &lock); err != nil {
		return refuse(corrupt, err)
	}
	if v.State == model.IssueClosed && lock.EndedAt == nil {
		end := lock.AcquiredAt
		lock.EndedAt = &end
	}
	if released {
		v.LastWorker = &lock
	} else {
		v.Lock = &lock
	}
	return nil
}
func (s *Store) saveIssueLease(ctx context.Context, tx *sql.Tx, issue model.Issue) error {
	lock, released := issue.Lock, false
	if lock == nil {
		lock, released = issue.LastWorker, true
	}
	// Release retains LastWorker; issue deletion cascades to the lease record.
	if lock == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,?) ON CONFLICT(issue_id) DO UPDATE SET value=excluded.value,released=excluded.released,observed=excluded.observed`, issue.ID, encode(lock), released, observeIssueLease(issue.State, issue.WorkStatus, released))
	if err != nil {
		return databaseError(err)
	}
	// Lease changes leave authored issue facts intact; only their audit head advances.
	s.noteChange(stateport.Change{Repository: issue.Repo, Upstream: issue.Upstream})
	return nil
}

// Released history needs a run scan only while its authored work status is active.
func observeIssueLease(state model.IssueState, status model.IssueWorkStatus, released bool) bool {
	return state == model.IssueOpen && (!released || status == model.IssueActive)
}

// Schema-19 migrations predate the explicit history marker. Their lease ended
// at expiry, without a native claim audit. Native CLI claims may have no
// transport reference and may be released exactly at expiry; their typed lock
// request always records Agent (even empty), unlike the old five-minute lock.
func markMigratedIssueLeases(ctx context.Context, readers, writer *sql.DB) error {
	set := `WITH native AS MATERIALIZED (
 SELECT DISTINCT resource_id FROM audit WHERE resource_type='issue' AND action='issue.lock'
 AND CASE WHEN json_valid(details) THEN json_type(details,'$.request.Agent') END IS NOT NULL
 ) SELECT issue_id FROM issue_leases
 WHERE released=1 AND coalesce(json_extract(value,'$.migrated'),0)=0
 AND coalesce(json_extract(value,'$.lease_session'),'')=''
 AND json_extract(value,'$.ended_at')=json_extract(value,'$.expires_at')
 AND cast(issue_id AS TEXT) NOT IN (SELECT resource_id FROM native)`
	var needed bool
	if err := readers.QueryRowContext(ctx, `SELECT EXISTS (`+set+`)`).Scan(&needed); err != nil {
		return databaseError(err)
	}
	if !needed {
		return nil
	}
	_, err := writer.ExecContext(ctx, `UPDATE issue_leases SET value=json_set(value,'$.migrated',json('true')) WHERE issue_id IN (`+set+`)`)
	return databaseError(err)
}
