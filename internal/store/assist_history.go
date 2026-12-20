package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"time"
)

const assistCycleColumns = `run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome,exit_code,cause,before_digest,after_digest,patch_digest,patch_size,patch_files,patch_state`

func readAssistHistory(ctx context.Context, tx *sql.Tx, r *stateport.Run) error {
	if !r.Origin.AssistRequested && !r.Origin.Assisted {
		return nil
	}
	h := &r.Assistance
	if err := tx.QueryRowContext(ctx, `SELECT count(nullif(actor,'')),coalesce(max(seq),0) FROM assist_cycles WHERE run_id=?`, r.ID).Scan(&h.Count, &h.LastSequence); err != nil {
		return databaseError(err)
	}
	var err error
	h.Cycles, err = listAssistCycles(ctx, tx, r.ID)
	if err != nil {
		return err
	}

	head, err := readAssistPatchHead(ctx, tx, r.ID)
	if err != nil {
		return err
	}
	h.Patch = head.Patch
	return readAssistSteps(ctx, tx, r)
}

func listAssistCycles(ctx context.Context, tx *sql.Tx, run string) ([]model.AssistCycle, error) {
	cycles, err := tx.QueryContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? ORDER BY seq LIMIT 200`, run)
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = cycles.Close() }()
	var result []model.AssistCycle
	for cycles.Next() {
		c, err := scanAssistCycle(cycles)
		if err != nil {
			return nil, databaseError(err)
		}
		result = append(result, c)
	}
	return result, databaseError(cycles.Err())
}

func readAssistSteps(ctx context.Context, tx *sql.Tx, r *stateport.Run) error {
	rows, err := tx.QueryContext(ctx, `SELECT c.step,sum(c.actor<>''),(SELECT outcome FROM assist_cycles latest WHERE latest.run_id=c.run_id AND latest.step=c.step ORDER BY seq DESC LIMIT 1) FROM assist_cycles c WHERE c.run_id=? GROUP BY c.step ORDER BY min(c.seq)`, r.ID)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	if r.Assistance.LastSequence > 0 {
		r.Assistance.StepCounts = map[string]int64{}
		r.Assistance.StepOutcomes = map[string]string{}
	}
	for rows.Next() {
		var step, outcome string
		var count int64
		if err = rows.Scan(&step, &count, &outcome); err != nil {
			return databaseError(err)
		}
		r.Assistance.Steps = append(r.Assistance.Steps, step)
		r.Assistance.StepCounts[step] = count
		r.Assistance.StepOutcomes[step] = outcome
	}
	return databaseError(rows.Err())
}

func readAssistCycle(ctx context.Context, tx *sql.Tx, q stateport.HoldAction) (model.AssistCycle, error) {
	return scanAssistCycle(tx.QueryRowContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? AND node_id=? AND pod_uid=? AND hold_generation=?`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation))
}

func scanAssistCycle(row interface{ Scan(...any) error }) (model.AssistCycle, error) {
	var c model.AssistCycle
	var started, files string
	var finished sql.NullString
	err := row.Scan(&c.RunID, &c.Sequence, &c.Step, &c.Actor, &c.NativeUID, &c.NodeID, &c.PodUID, &c.Generation, &started, &finished, &c.Outcome, &c.Exit, &c.Cause, &c.BeforeDigest, &c.AfterDigest, &c.Patch.Digest, &c.Patch.Size, &files, &c.Patch.State)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(files), &c.Patch.Files); err != nil {
		return c, undecodable(cycleRecord, err)
	}
	c.Patch.Version = c.Sequence
	if c.StartedAt, err = time.Parse(time.RFC3339Nano, started); err != nil {
		return c, undecodable(cycleRecord, err)
	}
	if finished.Valid {
		at, err := time.Parse(time.RFC3339Nano, finished.String)
		if err != nil {
			return c, undecodable(cycleRecord, err)
		}
		c.FinishedAt = &at
	}
	return c, nil
}
