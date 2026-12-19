package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// OpenNodeAttempts is the explicit upstream dispatch's durable boundary. It
// runs while the native Workflow is paused, before any replacement Pod starts.
// Replaying the same accepted cycle is harmless; ordinary PutNodes cannot open
// an attempt or change its retained history.
func (s *Store) OpenNodeAttempts(ctx context.Context, id string, cycle int64, attempts map[string]int) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		r, err := s.nodeRestartRun(ctx, tx, id, cycle)
		if err != nil {
			return err
		}
		nodes, err := readNodes(ctx, tx, id)
		if err != nil {
			return err
		}
		change, valid := stateport.OpenNodeAttemptSet(nodes, cycle, attempts)
		if !valid {
			return refuse(nodeBinding, nil)
		}
		if len(change.Changed) == 0 {
			return nil
		}
		for _, n := range change.Changed {
			if _, err = tx.ExecContext(ctx, `UPDATE nodes SET value=?,sequence=0 WHERE run_id=? AND node_id=?`, encode(n), id, n.NodeID); err != nil {
				return databaseError(err)
			}
		}
		// Invalidate outstanding batches as well as their completion receipt.
		if _, err = tx.ExecContext(ctx, `UPDATE runs SET evidence_sequence=evidence_sequence+1,evidence_complete=0,evidence_expected=0,evidence_received=0 WHERE id=?`, id); err != nil {
			return databaseError(err)
		}
		previous, err := readAttemptSteps(ctx, tx, id)
		if err != nil {
			return err
		}
		steps := stateport.RestartedSteps(r, previous, change.Nodes, cycle)
		return s.saveNativeProgress(ctx, tx, id, stateport.Progress{Steps: steps})
	})
}

func (s *Store) nodeRestartRun(ctx context.Context, tx *sql.Tx, id string, cycle int64) (stateport.Run, error) {
	r, err := loadRun(ctx, tx, id)
	if err != nil {
		return r, err
	}
	var accepted bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM assist_cycles WHERE run_id=? AND seq=? AND actor<>'' AND native_uid=?)`, id, cycle, r.Origin.NativeUID()).Scan(&accepted)
	if err != nil {
		return r, databaseError(err)
	}
	if terminal(r.Status) || !r.Origin.HasAssistance() || !accepted {
		return r, refuse(conflict, nil)
	}
	r.Admission.Plan, err = readPlan(ctx, tx, id)
	return r, err
}

func readAttemptSteps(ctx context.Context, tx *sql.Tx, id string) ([]stepmodel.RunStep, error) {
	var body string
	err := tx.QueryRowContext(ctx, `SELECT value FROM native_steps WHERE run_id=?`, id).Scan(&body)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, databaseError(err)
	}
	var previous []stepmodel.RunStep
	if err := json.Unmarshal([]byte(body), &previous); err != nil {
		return nil, undecodable(stepsRecord, err)
	}
	return previous, nil
}
