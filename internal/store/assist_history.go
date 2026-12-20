package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"time"
)

const assistCycleColumns = `run_id,seq,step,actor,native_uid,node_id,pod_uid,hold_generation,started_at,finished_at,outcome,exit_code,cause,before_digest,after_digest,patch_digest,patch_size,patch_files,patch_state,fix_sha`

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
	rows, err := tx.QueryContext(ctx, `WITH steps AS (
 SELECT step,sum(actor<>'') AS picked,min(seq) AS first,max(seq) AS last
 FROM assist_cycles WHERE run_id=? GROUP BY step
 )
 SELECT steps.step,steps.picked,c.native_uid,c.node_id,c.pod_uid,c.hold_generation,c.outcome,c.started_at
 FROM steps JOIN assist_cycles c ON c.run_id=? AND c.seq=steps.last ORDER BY steps.first`, r.ID, r.ID)
	if err != nil {
		return databaseError(err)
	}
	defer func() { _ = rows.Close() }()
	if r.Assistance.LastSequence > 0 {
		r.Assistance.StepCounts = map[string]int64{}
		r.Assistance.StepOutcomes = map[string]string{}
		r.Assistance.StepCycles = map[string]model.AssistCycle{}
	}
	for rows.Next() {
		var c model.AssistCycle
		var count int64
		var started string
		if err = rows.Scan(&c.Step, &count, &c.NativeUID, &c.NodeID, &c.PodUID, &c.Generation, &c.Outcome, &started); err != nil {
			return databaseError(err)
		}
		if c.StartedAt, err = time.Parse(time.RFC3339Nano, started); err != nil {
			return databaseError(err)
		}
		r.Assistance.Steps = append(r.Assistance.Steps, c.Step)
		r.Assistance.StepCounts[c.Step] = count
		r.Assistance.StepOutcomes[c.Step] = c.Outcome
		r.Assistance.StepCycles[c.Step] = c
	}
	return databaseError(rows.Err())
}

func readAssistCycle(ctx context.Context, tx *sql.Tx, q stateport.HoldAction) (model.AssistCycle, error) {
	return scanAssistCycle(tx.QueryRowContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? AND node_id=? AND pod_uid=? AND hold_generation=?`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation))
}

func scanAssistCycle(row interface{ Scan(...any) error }) (model.AssistCycle, error) {
	var c model.AssistCycle
	var started, files string
	var finished, fix sql.NullString
	err := row.Scan(&c.RunID, &c.Sequence, &c.Step, &c.Actor, &c.NativeUID, &c.NodeID, &c.PodUID, &c.Generation, &started, &finished, &c.Outcome, &c.Exit, &c.Cause, &c.BeforeDigest, &c.AfterDigest, &c.Patch.Digest, &c.Patch.Size, &files, &c.Patch.State, &fix)
	if err != nil {
		return c, err
	}
	if err = json.Unmarshal([]byte(files), &c.Patch.Files); err != nil {
		return c, undecodable(cycleRecord, err)
	}
	c.Patch.Version = c.Sequence
	c.FixSHA = fix.String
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
