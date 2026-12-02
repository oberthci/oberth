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
func (s *Store) markArmedFailure(ctx context.Context, tx *sql.Tx, r *stateport.Run) error {
	if r.Origin.HasAssistance() {
		return nil
	}
	var step string
	err := tx.QueryRowContext(ctx, `SELECT step FROM assist_cycles WHERE run_id=? ORDER BY seq LIMIT 1`, r.ID).Scan(&step)
	if err == nil {
		r.Origin.Assisted = true
		r.Origin.AssistanceExclusion = model.AssistanceExclusion{Reason: model.AssistanceHeld, Step: step}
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
			return refuse(corrupt, err)
		}
		r.Origin.HoldExcluded = true
		r.Origin.AssistanceExclusion = model.HeldExclusion(event.Data, s.options.Clock())
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return databaseError(err)
	}
	for _, entry := range r.Admission.Plan.Entries {
		if !entry.HoldArmed {
			continue
		}
		nodes, err := readNodes(ctx, tx, r.ID)
		if err != nil {
			return err
		}
		r.Origin.AssistanceExclusion = stateport.ArmedStepExclusion(r.Admission.Plan, nodes)
		r.Origin.HoldExcluded = r.Origin.AssistanceExclusion.Reason != ""
		break
	}
	return nil
}
