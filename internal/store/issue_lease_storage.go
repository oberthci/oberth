package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func readIssueLease(ctx context.Context, tx *sql.Tx, v *model.Issue) error {
	var raw sql.NullString
	var released bool
	err := tx.QueryRowContext(ctx, `SELECT value,released FROM issue_leases WHERE issue_id=?`, v.ID).Scan(&raw, &released)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return databaseError(err)
	}
	return decodeIssueLease(v, raw, released)
}

// Keep acquisition metadata in the lease row, outside the public lock.
type storedIssueLease struct {
	*model.IssueLock
	FromPush bool `json:"from_push,omitempty"`
}

func decodeIssueLease(v *model.Issue, raw sql.NullString, released bool) error {
	v.Lock, v.LastWorker = nil, nil
	if !raw.Valid {
		return nil
	}
	var row storedIssueLease
	if err := json.Unmarshal([]byte(raw.String), &row); err != nil || row.IssueLock == nil {
		return undecodable(leaseRecord, err)
	}
	lock := row.IssueLock
	lock.FromPush = row.FromPush
	if v.State == model.IssueClosed && lock.EndedAt == nil {
		end := lock.AcquiredAt
		lock.EndedAt = &end
	}
	if released {
		v.LastWorker = lock
	} else {
		v.Lock = lock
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
	_, err := tx.ExecContext(ctx, `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?,?,?,?) ON CONFLICT(issue_id) DO UPDATE SET value=excluded.value,released=excluded.released,observed=excluded.observed`, issue.ID, encode(storedIssueLease{lock, lock.FromPush}), released, observeIssueLease(issue.State, released))
	if err != nil {
		return databaseError(err)
	}
	// Lease changes leave authored issue facts intact; only their audit head advances.
	s.noteChange(stateport.Change{Repository: issue.Repo, Upstream: issue.Upstream})
	return nil
}

// Only unreleased open claims participate in session liveness.
func observeIssueLease(state model.IssueState, released bool) bool {
	return state == model.IssueOpen && !released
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
