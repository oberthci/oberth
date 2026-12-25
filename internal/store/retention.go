package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

// BeginPurge records durable intent after checking current protection.
func (s *Store) BeginPurge(ctx context.Context, action stateport.Action, runID, receipt string) error {
	if receipt == "" {
		return refuse(invalid, nil)
	}
	return s.change(ctx, mutation{action.Actor, "logs.purge.begin", "run", runID, receipt}, func(tx *sql.Tx) error {
		var previous string
		var completed bool
		err := tx.QueryRowContext(ctx, `SELECT receipt,completed FROM purge WHERE run_id=?`, runID).Scan(&previous, &completed)
		if err == nil {
			if previous != receipt {
				return refuse(purgeReceiptChanged, nil)
			}
			if !completed {
				if err := purgeable(ctx, tx, runID); err != nil {
					return err
				}
			}
			return unchanged{}
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return databaseError(err)
		}
		if err := purgeable(ctx, tx, runID); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO purge(run_id,receipt,completed) VALUES(?,?,0)`, runID, receipt)
		return databaseError(err)
	}, action.Events...)
}

// FinishPurge acknowledges removed evidence bytes once for the recorded intent.
func (s *Store) FinishPurge(ctx context.Context, action stateport.Action, runID, receipt string) error {
	if err := s.purgeStep("finish.before-acquire"); err != nil {
		return err
	}
	return s.change(ctx, mutation{action.Actor, "logs.purge.finish", "run", runID, receipt}, func(tx *sql.Tx) error {
		if err := s.purgeStep("finish.after-acquire"); err != nil {
			return err
		}
		var previous, snapshot string
		var completed bool
		err := tx.QueryRowContext(ctx, `SELECT receipt,completed,snapshot FROM purge WHERE run_id=?`, runID).Scan(&previous, &completed, &snapshot)
		if err != nil || previous != receipt {
			return refuse(purgeReceiptChanged, err)
		}
		if completed {
			return unchanged{}
		}
		if err := checkPurgeFinish(ctx, tx, runID, snapshot); err != nil {
			return err
		}
		return s.updatePurgeFinish(ctx, tx, runID, receipt)
	}, action.Events...)
}

func checkPurgeFinish(ctx context.Context, tx *sql.Tx, runID, snapshot string) error {
	if snapshot == "" {
		return purgeable(ctx, tx, runID)
	}
	var record archivePurgeRecord
	if err := json.Unmarshal([]byte(snapshot), &record); err != nil || !validArchiveSnapshot(record.ArchiveSnapshot) {
		return undecodable(archiveRecord, err)
	}
	if !durableArchiveRemoval(record.Removal) {
		return refuse(purgeReconciliation, nil)
	}
	return nil
}

func (s *Store) updatePurgeFinish(ctx context.Context, tx *sql.Tx, runID, receipt string) error {
	if err := s.purgeStep("finish.before-update"); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE purge SET completed=1,completed_at=? WHERE run_id=? AND receipt=?`, s.options.Clock().UTC().Format(time.RFC3339Nano), runID, receipt)
	if err != nil {
		return databaseError(err)
	}
	count, err := result.RowsAffected()
	if err != nil || count != 1 {
		return refuse(purgeReceiptChanged, err)
	}
	return s.purgeStep("finish.after-update")
}

func purgeable(ctx context.Context, tx *sql.Tx, runID string) error {
	r, err := loadRun(ctx, tx, runID)
	if err != nil {
		return err
	}
	known, _, _, err := archiveDependencies(ctx, tx, runID, false)
	if err != nil {
		return err
	}
	if !known {
		return refuse(purgeProtected, nil)
	}
	reason, err := retainedLogProtection(ctx, tx, r)
	if err != nil {
		return err
	}
	if reason == "run is active" {
		return refuse(purgeRunning, nil)
	}
	if reason != archiveEligibilityUnknown {
		return refuse(purgeProtected, nil)
	}
	return nil
}

const archiveEligibilityUnknown = "archive eligibility unknown"

// These rowsets and predicates define log blockers for both retention authority
// and the installation preview. Query traversal and reason ordering stay local.
const (
	pendingLogWorkSQL         = `status='pending'`
	logObligationBlockersSQL  = `SELECT run_id FROM obligations WHERE value<>''`
	logPublicationBlockersSQL = `SELECT run_id FROM publications WHERE ` + pendingLogWorkSQL
	logPromotionBlockersSQL   = `SELECT run_id FROM promotions WHERE ` + pendingLogWorkSQL + `
UNION SELECT json_extract(value,'$.source_run_id') FROM promotions WHERE ` + pendingLogWorkSQL
	logInspectionBlockerSQL = `EXISTS(SELECT 1 FROM assist_cycles WHERE run_id=child.id)`
	logLineageBlockerSQL    = `(` + logInspectionBlockerSQL + ` OR child.archive_unknown<>0 OR child.archive_handoff='')`
)

const retainedLogProtectionSQL = `WITH RECURSIVE dependents(id) AS (
SELECT ? UNION SELECT child.id FROM runs child INDEXED BY run_ref JOIN dependents p
ON json_extract(child.origin,'$.resumed_from')=p.id WHERE child.repo_id=? AND child.ref=?)
SELECT CASE
WHEN EXISTS(SELECT 1 FROM (` + logObligationBlockersSQL + `) b JOIN dependents d ON b.run_id=d.id) THEN 'durable work protects logs'
WHEN EXISTS(SELECT 1 FROM (` + logPublicationBlockersSQL + `) b JOIN dependents d ON b.run_id=d.id) THEN 'publication protects logs'
WHEN EXISTS(SELECT 1 FROM (` + logPromotionBlockersSQL + `) b JOIN dependents d ON b.run_id=d.id) THEN 'promotion protects logs'
WHEN EXISTS(SELECT 1 FROM dependents d JOIN runs child ON child.id=d.id WHERE d.id<>? AND
` + logLineageBlockerSQL + `) THEN 'resume lineage protects logs'
ELSE ? END`

// retainedLogProtection supplies both writer checks and read-only previews.
// Callers hold their own transaction so the run and its blockers share a view.
func retainedLogProtection(ctx context.Context, tx *sql.Tx, r stateport.Run) (string, error) {
	if !terminal(r.Status) {
		return "run is active", nil
	}
	assisted, err := inspectionProtectsLogs(ctx, tx, r.ID)
	if err != nil {
		return "", err
	}
	if assisted {
		return "inspection protects logs", nil
	}
	var reason string
	err = tx.QueryRowContext(ctx, retainedLogProtectionSQL, r.ID, r.RepositoryID, r.Ref, r.ID, archiveEligibilityUnknown).Scan(&reason)
	return reason, databaseError(err)
}

func inspectionProtectsLogs(ctx context.Context, tx *sql.Tx, id string) (bool, error) {
	var protected bool
	err := tx.QueryRowContext(ctx, `SELECT `+logInspectionBlockerSQL+` FROM runs child WHERE child.id=?`, id).Scan(&protected)
	return protected, databaseError(err)
}

// Readiness has a reserved connection and performs no mutation or audit scan.
func (s *Store) Readiness(ctx context.Context) error {
	return checkProtocol(ctx, s.readiness, stateport.Options{Protocol: s.options.Protocol, Schema: Schema})
}

// Idle reports durable obligations, not native execution capacity.
func (s *Store) Idle(ctx context.Context) (bool, error) {
	var busy bool
	err := s.idle.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM runs WHERE status IN ('queued','running')) OR EXISTS(SELECT 1 FROM obligations
WHERE value<>'') OR EXISTS(SELECT 1 FROM publications WHERE status='pending')`).Scan(&busy)
	return !busy, databaseError(err)
}

// PurgeReceipt returns the durable evidence-removal acknowledgement.
func (s *Store) PurgeReceipt(ctx context.Context, runID string) (stateport.PurgeReceipt, error) {
	result := stateport.PurgeReceipt{RunID: runID}
	var completed string
	err := s.readers.QueryRowContext(ctx, "SELECT receipt,completed,completed_at FROM purge WHERE run_id=?", runID).Scan(&result.ID, &result.Completed, &completed)
	if err != nil {
		return result, databaseError(err)
	}
	if result.Completed {
		result.CompletedAt, err = archiveTime(completed)
	}
	return result, err
}
