package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/oberthci/oberth/internal/stateport"
)

// HoldRelease reads release intent and acknowledgement for one native hold.
// Generation zero reads the latest release for an unobserved helper generation.
func (s *Store) HoldRelease(ctx context.Context, q stateport.HoldAction) (string, error) {
	return holdRelease(ctx, s.readers, q)
}

func holdRelease(ctx context.Context, db protocolReader, q stateport.HoldAction) (string, error) {
	generation := ""
	args := []any{q.RunID, q.NodeID, q.PodUID}
	if q.Cycle.Generation != 0 {
		generation = ` AND json_extract(details,'$.Cycle.Generation')=?`
		args = append(args, q.Cycle.Generation)
	}
	args = append(args, q.Cycle.NativeUID)
	var operation string
	err := db.QueryRowContext(ctx, `SELECT json_extract(details,'$.Cycle.Operation') FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?`+generation+`
 AND json_extract(details,'$.Cycle.NativeUID')=?
 AND json_extract(details,'$.Cycle.Operation') IN ('abandon','abandon_ack') ORDER BY id DESC LIMIT 1`, args...).Scan(&operation)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		return "", databaseError(err)
	}
	if operation == "abandon_ack" {
		return "released", nil
	}
	return "pending", nil
}

func (s *Store) releaseHold(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	state, err := holdRelease(ctx, tx, w.q)
	if err != nil {
		return err
	}
	if w.q.Cycle.Operation == "abandon_ack" {
		if state == "released" {
			return unchanged{}
		}
		if state != "pending" {
			return refuse(conflict, nil)
		}
		return acknowledgeRelease(ctx, tx, w.q)
	}
	if state == "released" {
		return stateport.CheckHoldRelease(state)
	}
	if terminal(w.run.Status) {
		return refuse(conflict, nil)
	}
	if state == "pending" {
		cycle, err := readAssistCycle(ctx, tx, w.q)
		if errors.Is(err, sql.ErrNoRows) {
			return unchanged{}
		}
		if err != nil {
			return err
		}
		if stateport.CheckAssistCycleOpen(cycle) != nil {
			return unchanged{}
		}
	}

	return s.assistCycle(ctx, tx, w)
}

func acknowledgeRelease(ctx context.Context, tx *sql.Tx, q stateport.HoldAction) error {
	var cancelled bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.Generation')=? AND json_extract(details,'$.Cycle.NativeUID')=?
 AND json_extract(details,'$.Step')=? AND json_extract(details,'$.Kind')='offer'
 AND json_extract(details,'$.Cycle.Outcome') IN ('canceled','lost'))`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation, q.Cycle.NativeUID, q.Step).Scan(&cancelled)
	if err != nil {
		return databaseError(err)
	}
	if cancelled {
		return refuse(conflict, nil)
	}
	_, err = tx.ExecContext(ctx, `UPDATE runs SET revision=revision+1 WHERE id=?`, q.RunID)
	return databaseError(err)
}

// HoldReleased reads retained completion for a missing live release selection.
// It is diagnostic-only; exact native identity still gates every release write.
func (s *Store) HoldReleased(ctx context.Context, runID string, step *string, nativeUID string) (bool, error) {
	var released bool
	err := s.readers.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND (? IS NULL OR json_extract(details,'$.Step')=?)
 AND json_extract(details,'$.Cycle.NativeUID')=?
 AND json_extract(details,'$.Cycle.Operation')='abandon_ack')`, runID, step, step, nativeUID).Scan(&released)
	return released, databaseError(err)
}
