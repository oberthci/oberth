package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// markArmedFailure reads native evidence inside the verdict's transaction.
func markArmedFailure(ctx context.Context, tx *sql.Tx, r *stateport.Run) error {
	if r.Origin.HasAssistance() && r.Origin.AssistanceExclusion.Reason != "" {
		return nil
	}
	if r.Origin.Resumed() {
		var err error
		r.Origin.AssistanceExclusion, err = resumedExclusion(ctx, tx, r.Origin.ResumedFrom)
		return err
	}
	var cycle model.AssistCycle
	err := tx.QueryRowContext(ctx, `SELECT step,outcome FROM assist_cycles WHERE run_id=? ORDER BY seq LIMIT 1`, r.ID).Scan(&cycle.Step, &cycle.Outcome)
	if err == nil {
		r.Origin.Assisted = true
		r.Origin.AssistanceExclusion = cycle.Exclusion()
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return databaseError(err)
	}
	var body string
	err = tx.QueryRowContext(ctx, `SELECT value FROM events WHERE json_extract(value,'$.run_id')=? AND kind='run.held' ORDER BY id LIMIT 1`, r.ID).Scan(&body)
	if err == nil {
		var event model.AgentEvent
		if err := json.Unmarshal([]byte(body), &event); err != nil {
			return undecodable(eventRecord, err)
		}
		r.Origin.HoldExcluded = true
		r.Origin.AssistanceExclusion = model.HeldExclusion(event.Data)
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return databaseError(err)
	}
	return markArmedNodes(ctx, tx, r)
}

func resumedExclusion(ctx context.Context, tx *sql.Tx, predecessor string) (model.AssistanceExclusion, error) {
	step := model.AssistanceUnknownStep
	err := tx.QueryRowContext(ctx, `SELECT coalesce(json_extract(summary,'$.failure.failed_step'),?) FROM runs WHERE id=?`, step, predecessor).Scan(&step)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return model.AssistanceExclusion{}, databaseError(err)
	}
	return model.AssistanceExclusion{Reason: model.AssistanceResumed, Step: step}, nil
}

func markArmedNodes(ctx context.Context, tx *sql.Tx, r *stateport.Run) error {
	for _, entry := range r.Admission.Plan.Entries {
		if !entry.HoldArmed {
			continue
		}
		nodes, err := readNodes(ctx, tx, r.ID)
		if err != nil {
			return err
		}
		r.Origin.AssistanceExclusion = stateport.ArmedStepExclusion(r.Admission.Plan, nodes)
		r.Origin.HoldExcluded = r.Origin.HoldExcluded || r.Origin.AssistanceExclusion.Reason != ""
		break
	}
	if r.Origin.HasAssistance() && r.Origin.AssistanceExclusion.Reason == "" {
		r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: model.AssistanceUnknownStep}
	}
	return nil
}
