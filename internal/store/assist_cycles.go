package store

import (
	"context"
	"database/sql"
	"errors"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type cycleWrite struct {
	actor string
	run   stateport.Run
	q     stateport.HoldAction
}

func (s *Store) assistCycle(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	q, c := w.q, *w.q.Cycle
	if c.Operation == "observe" && c.Cause == "dispatch_unknown" {
		return clearObservedDispatch(ctx, tx, w)
	}
	if c.Operation == "finish" || c.Operation == "observe" {
		return s.closeAssistCycles(ctx, tx, w)
	}
	cycle, err := s.joinAssistCycle(ctx, tx, w)
	if err != nil {
		return err
	}
	if cycle.Sequence == 0 {
		_, err = tx.ExecContext(ctx, `UPDATE runs SET revision=revision+1 WHERE id=?`, q.RunID)
		return databaseError(err)
	}
	if outcome := c.HoldOutcome(); outcome != "" {
		finish := c
		finish.Operation, finish.Outcome = "finish", outcome
		w.q.Cycle = &finish
		if err = s.closeAssistCycles(ctx, tx, w); err != nil {
			return err
		}
	}
	if c.Patch != nil {
		if err = saveAssistPatch(ctx, tx, &w, cycle); err != nil {
			return err
		}
	}
	if w.run.Origin.AssistanceExclusion.Reason == "" {
		w.run.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: q.Step}
	}
	w.run.Origin.Assisted = true
	_, err = tx.ExecContext(ctx, `UPDATE runs SET origin=?,revision=revision+1 WHERE id=?`, encode(w.run.Origin), q.RunID)
	return databaseError(err)
}

func clearObservedDispatch(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	q := w.q
	result, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET cause='' WHERE run_id=? AND step=? AND node_id=? AND pod_uid=? AND native_uid=? AND hold_generation=? AND outcome='open' AND cause='dispatch_unknown'`, q.RunID, q.Step, q.NodeID, q.PodUID, q.Cycle.NativeUID, q.Cycle.Generation)
	if err != nil {
		return databaseError(err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return databaseError(err)
	}
	if n == 0 {
		return unchanged{}
	}
	_, err = tx.ExecContext(ctx, `UPDATE runs SET revision=revision+1 WHERE id=?`, q.RunID)
	return databaseError(err)
}

func (s *Store) joinAssistCycle(ctx context.Context, tx *sql.Tx, w cycleWrite) (model.AssistCycle, error) {
	if _, err := s.closeOlderAssistCycles(ctx, tx, w); err != nil {
		return model.AssistCycle{}, err
	}
	cycle, err := readAssistCycle(ctx, tx, w.q)
	if errors.Is(err, sql.ErrNoRows) {
		if w.q.Cycle.Operation == "abandon" {
			return cycle, nil
		}
		return s.openAssistCycle(ctx, tx, w)
	}
	if err != nil {
		return cycle, err
	}
	c := w.q.Cycle
	if c.Operation == "pickup" && !stateport.NeedsAssistPickup(cycle) {
		return cycle, unchanged{}
	}
	if c.RepeatsFix(cycle) {
		return cycle, unchanged{}
	}
	err = advanceAssistCycle(ctx, tx, w, &cycle)
	return cycle, err
}

func (s *Store) openAssistCycle(ctx context.Context, tx *sql.Tx, w cycleWrite) (model.AssistCycle, error) {
	q, c := w.q, *w.q.Cycle
	var cycle model.AssistCycle
	if !c.OpensCycle() || c.FixSHA != "" {
		return cycle, refuse(conflict, nil)
	}
	outcome, err := holdOfferOutcome(ctx, tx, q)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return cycle, databaseError(err)
	}
	if outcome == "lost" {
		return cycle, refuse(conflict, nil)
	}
	var generation int64
	err = tx.QueryRowContext(ctx, `SELECT coalesce(max(hold_generation),0) FROM assist_cycles WHERE run_id=? AND node_id=? AND pod_uid=?`, q.RunID, q.NodeID, q.PodUID).Scan(&generation)
	if err != nil {
		return cycle, databaseError(err)
	}
	if c.Generation <= generation {
		return cycle, refuse(conflict, nil)
	}
	cycle = model.AssistCycle{RunID: q.RunID, Step: q.Step, Actor: c.Operator("", w.actor), NativeUID: c.NativeUID, NodeID: q.NodeID, PodUID: q.PodUID, Generation: c.Generation, StartedAt: s.options.Clock().UTC(), Outcome: "open"}
	err = tx.QueryRowContext(ctx, `SELECT coalesce(max(seq),0)+1 FROM assist_cycles WHERE run_id=?`, q.RunID).Scan(&cycle.Sequence)
	if err != nil {
		return cycle, databaseError(err)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO assist_cycles(run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,outcome) VALUES(?,?,?,?,?,?,?,?,?,?)`, cycle.RunID, cycle.Sequence, cycle.Step, cycle.Actor, cycle.NativeUID, cycle.NodeID, cycle.PodUID, cycle.Generation, cycle.StartedAt.Format(timestampFormat), cycle.Outcome)
	if err != nil {
		return cycle, refuse(conflict, err)
	}
	return cycle, nil
}

func advanceAssistCycle(ctx context.Context, tx *sql.Tx, w cycleWrite, cycle *model.AssistCycle) error {
	c := *w.q.Cycle
	if err := stateport.CheckAssistCycleOpen(*cycle); err != nil {
		return err
	}
	if c.ReplacesFix(*cycle) {
		return refuse(conflict, nil)
	}
	if c.BeforeDigest != "" && cycle.BeforeDigest != "" && cycle.BeforeDigest != c.BeforeDigest {
		return refuse(conflict, nil)
	}
	if c.BeforeDigest != "" {
		cycle.BeforeDigest = c.BeforeDigest
	}
	if c.AfterDigest != "" {
		cycle.AfterDigest = c.AfterDigest
	}
	if c.Exit != nil || c.Cause != "" {
		cycle.Exit, cycle.Cause = c.Exit, c.Cause
	}
	cycle.Actor = c.Operator(cycle.Actor, w.actor)
	_, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET actor=?,exit_code=?,cause=?,before_digest=?,after_digest=?,fix_sha=coalesce(fix_sha,nullif(?,'')) WHERE run_id=? AND seq=? AND outcome='open'`, cycle.Actor, cycle.Exit, cycle.Cause, cycle.BeforeDigest, cycle.AfterDigest, c.FixSHA, cycle.RunID, cycle.Sequence)
	return databaseError(err)
}

func saveAssistPatch(ctx context.Context, tx *sql.Tx, w *cycleWrite, cycle model.AssistCycle) error {
	p := *w.q.Cycle.Patch
	if w.q.Cycle.FixSHA != "" {
		head, err := readAssistPatchHead(ctx, tx, w.q.RunID)
		if err != nil {
			return err
		}
		if head.Patch.State == "blocked" || head.AfterDigest != "" && head.AfterDigest != w.q.Cycle.BeforeDigest {
			return refuse(conflict, nil)
		}
	}
	if !stateport.RecordPatchInvalidation(&w.run, w.q.Cycle.PassedBeforePatch, w.q.Cycle.PrePatchInFlight) {
		return refuse(invalid, nil)
	}
	if p.Files == nil {
		p.Files = []string{}
	}
	result, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET patch_digest=?,patch_size=?,patch_files=?,patch_state=? WHERE run_id=? AND seq=? AND outcome='open'`, p.Digest, p.Size, encode(p.Files), p.State, cycle.RunID, cycle.Sequence)
	if err != nil {
		return databaseError(err)
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return refuse(conflict, nil)
	}
	return databaseError(err)
}

// A higher generation closes an unreported predecessor before opening its cycle.
func (s *Store) closeOlderAssistCycles(ctx context.Context, tx *sql.Tx, w cycleWrite) (bool, error) {
	c := w.q.Cycle
	result, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET outcome='unknown',cause='generation_advanced',exit_code=NULL,finished_at=? WHERE run_id=? AND node_id=? AND native_uid=? AND hold_generation<? AND outcome='open'`, s.options.Clock().UTC().Format(timestampFormat), w.run.ID, w.q.NodeID, c.NativeUID, c.Generation)
	if err != nil {
		return false, databaseError(err)
	}
	n, err := result.RowsAffected()
	return n != 0, databaseError(err)
}

func (s *Store) closeAssistCycles(ctx context.Context, tx *sql.Tx, w cycleWrite) error {
	c := w.q.Cycle
	if c.Operation == "observe" {
		closed, err := s.closeOlderAssistCycles(ctx, tx, w)
		if err != nil {
			return err
		}
		if !closed {
			return unchanged{}
		}
	} else {
		result, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET outcome=CASE WHEN hold_generation=? THEN ? ELSE 'unknown' END,cause=CASE WHEN hold_generation=? THEN ? ELSE 'generation_advanced' END,exit_code=CASE WHEN hold_generation=? THEN ? ELSE NULL END,finished_at=? WHERE run_id=? AND node_id=? AND step=? AND native_uid=? AND (hold_generation<? OR (hold_generation=? AND pod_uid=?)) AND outcome='open'`, c.Generation, c.Outcome, c.Generation, c.Cause, c.Generation, c.Exit, s.options.Clock().UTC().Format(timestampFormat), w.run.ID, w.q.NodeID, w.q.Step, c.NativeUID, c.Generation, c.Generation, w.q.PodUID)
		if err != nil {
			return databaseError(err)
		}
		n, err := result.RowsAffected()
		if err != nil || n == 0 {
			return refuse(conflict, err)
		}
	}
	_, err := tx.ExecContext(ctx, `UPDATE runs SET revision=revision+1 WHERE id=?`, w.run.ID)
	return databaseError(err)
}

func (s *Store) closeRunAssistCycles(ctx context.Context, tx *sql.Tx, r stateport.Run, outcome string) error {
	if err := s.endRunHolds(ctx, tx, r, outcome); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, `UPDATE assist_cycles SET outcome=?,cause='',exit_code=NULL,finished_at=? WHERE run_id=? AND outcome='open'`, outcome, s.options.Clock().UTC().Format(timestampFormat), r.ID)
	return databaseError(err)
}
