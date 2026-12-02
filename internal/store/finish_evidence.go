package store

import (
	"context"
	"database/sql"
	"github.com/oberthci/oberth/internal/stateport"
)

// markArmedFailure reads native evidence inside the verdict's transaction.
func markArmedFailure(ctx context.Context, tx *sql.Tx, r *stateport.Run) error {
	if r.Origin.HasAssistance() {
		return nil
	}
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assist_cycles WHERE run_id=?),
EXISTS(SELECT 1 FROM events WHERE json_extract(value,'$.run_id')=? AND kind='run.held')`, r.ID, r.ID).Scan(&r.Origin.Assisted, &r.Origin.HoldExcluded); err != nil {
		return databaseError(err)
	}
	if r.Origin.HasAssistance() {
		return nil
	}
	for _, entry := range r.Admission.Plan.Entries {
		if !entry.HoldArmed {
			continue
		}
		nodes, err := readNodes(ctx, tx, r.ID)
		if err != nil {
			return err
		}
		r.Origin.HoldExcluded = stateport.ArmedStepMayHaveHeld(r.Admission.Plan, nodes)
		break
	}
	return nil
}
