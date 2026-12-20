package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// RecordHoldLoss closes a confirmed generation and journals its end in one write.
func (s *Store) RecordHoldLoss(ctx context.Context, h model.LiveHold) error {
	if h.NativeUID == "" || h.NodeID == "" || !stepmodel.HoldLossReason(h.LossCause) {
		return refuse(invalid, nil)
	}
	if settled, err := s.holdLossSettled(ctx, h); err != nil || settled {
		return err
	}
	return s.observe(ctx, func(tx *sql.Tx) error {
		r, err := readRun(ctx, tx, h.RunID, false)
		if err != nil {
			return err
		}
		if r.Origin.NativeUID() != h.NativeUID || !r.Origin.AssistRequested || r.Status == stepmodel.RunCancelled {
			return unchanged{}
		}
		return s.recordHoldLoss(ctx, tx, r, h)
	})
}

// Every later observation repeats the loss. Only its first record takes the writer.
func (s *Store) holdLossSettled(ctx context.Context, h model.LiveHold) (bool, error) {
	a, err := holdLossCandidate(ctx, s.readers, h)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, databaseError(err)
	}
	outcome, err := holdOfferOutcome(ctx, s.readers, stateport.CancelHoldAction(h.RunID, a))
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return outcome == "lost", databaseError(err)
}

func (s *Store) recordHoldLoss(ctx context.Context, tx *sql.Tx, r stateport.Run, h model.LiveHold) error {
	a, err := holdLossCandidate(ctx, tx, h)
	if errors.Is(err, sql.ErrNoRows) {
		return unchanged{}
	}
	if err != nil {
		return err
	}
	q := stateport.CancelHoldAction(r.ID, a)
	closed, err := holdOfferClosure(ctx, tx, q, stateport.HoldAudit.ClosesBeforeLoss)
	if err != nil || closed != nil {
		return holdLossSkip(err)
	}
	release, err := holdRelease(ctx, tx, q)
	if err != nil || release != "" {
		return holdLossSkip(err)
	}
	return s.writeHoldLoss(ctx, tx, r, holdLossWrite{audit: stateport.LostHoldOffer(a, h.LossCause), at: h.End.UTC(), exit: h.LastExit})
}

func holdLossSkip(err error) error {
	if err != nil {
		return err
	}
	return unchanged{}
}

func holdLossCandidate(ctx context.Context, db protocolReader, h model.LiveHold) (stateport.HoldAudit, error) {
	var raw string
	err := db.QueryRowContext(ctx, `SELECT details FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.Cycle.NativeUID')=?
 AND (?='' OR (json_extract(details,'$.PodUID')=? AND coalesce(json_extract(details,'$.Cycle.RestartCount'),0)=?))
 AND (?=0 OR json_extract(details,'$.Cycle.Generation')=?)
 AND (json_extract(details,'$.Kind')='offer' AND json_extract(details,'$.Cycle.Outcome')=''
 OR json_extract(details,'$.Cycle.Operation') IN ('claim','pickup','reserve','exec','resume'))
 ORDER BY CASE WHEN ?<>'' THEN json_extract(details,'$.Cycle.Generation') ELSE 0 END DESC,id DESC LIMIT 1`,
		h.RunID, h.NodeID, h.NativeUID, h.PodUID, h.PodUID, h.RestartCount, h.Generation, h.Generation, h.PodUID).Scan(&raw)
	var a stateport.HoldAudit
	if err != nil {
		return a, err
	}
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		return a, undecodable(auditRecord, err)
	}
	return a, nil
}

type holdLossWrite struct {
	audit stateport.HoldAudit
	at    time.Time
	exit  *int
}

func (s *Store) writeHoldLoss(ctx context.Context, tx *sql.Tx, r stateport.Run, w holdLossWrite) error {
	q := stateport.CancelHoldAction(r.ID, w.audit)
	record, err := readHoldRecord(ctx, tx, q, false)
	if err != nil {
		return err
	}
	people, err := readHoldParticipants(ctx, tx, q)
	if err != nil {
		return err
	}
	at := w.at
	if at.IsZero() {
		at = s.options.Clock().UTC()
	}
	event, err := stateport.HoldEndEvent(r, model.HoldEnd{Outcome: "lost", Reason: w.audit.Cycle.Cause, ExitCode: w.exit, Participants: people, At: at}, record)
	if err != nil {
		return err
	}
	inserted, err := s.insertHoldEnd(ctx, tx, event)
	if err != nil || !inserted {
		return holdLossSkip(err)
	}
	if err := s.appendAudit(ctx, tx, mutation{"native", "run.assist", "run", r.ID, w.audit}); err != nil {
		return err
	}
	return s.finishLostCycle(ctx, tx, q, at.Format(timestampFormat))
}

func (s *Store) finishLostCycle(ctx context.Context, tx *sql.Tx, q stateport.HoldAction, at string) error {
	// A previously closed cycle is immutable. Its later loss lives in the journal.
	result, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET outcome='lost', cause='', exit_code=NULL, finished_at=?
 WHERE run_id=? AND step=? AND node_id=? AND pod_uid=? AND native_uid=? AND hold_generation=? AND outcome='open'`,
		at, q.RunID, q.Step, q.NodeID, q.PodUID, q.Cycle.NativeUID, q.Cycle.Generation)
	if err != nil {
		return databaseError(err)
	}
	n, err := result.RowsAffected()
	if err == nil && n > 0 {
		_, err = tx.ExecContext(ctx, `UPDATE runs SET revision=revision+1 WHERE id=?`, q.RunID)
	}
	return databaseError(err)
}
