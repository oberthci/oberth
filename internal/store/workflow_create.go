package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// ClaimWorkflowCreate reserves the fixed name before dispatch. Only its winner
// may POST; a crash after this write leaves a read-only recovery obligation.
func (s *Store) ClaimWorkflowCreate(ctx context.Context, id string) (bool, error) {
	fresh := false
	err := s.observe(ctx, func(tx *sql.Tx) error {
		r, err := loadRun(ctx, tx, id)
		if err != nil {
			return err
		}
		if !r.HasAdmission {
			return refuse(noAdmission, nil)
		}
		if terminal(r.Status) {
			return refuse(terminalRun, nil)
		}
		if r.Origin.WorkflowName != "" {
			return unchanged{}
		}
		r.Origin.WorkflowName = nativebinding.WorkflowName(r.ID)
		_, err = tx.ExecContext(ctx, `UPDATE runs SET origin=? WHERE id=?`, encode(r.Origin), r.ID)
		fresh = err == nil
		return databaseError(err)
	})
	return fresh, err
}

// RecordWorkflowCreateResult preserves the POST diagnostic before app settlement.
// It changes neither the run verdict nor its control revision.
func (s *Store) RecordWorkflowCreateResult(ctx context.Context, id string, result model.WorkflowCreateResult) error {
	return s.observe(ctx, func(tx *sql.Tx) error {
		r, err := loadRun(ctx, tx, id)
		if err != nil {
			return err
		}
		if !r.HasAdmission {
			return refuse(noAdmission, nil)
		}
		if r.Origin.NativeUID() != "" {
			return refuse(workflowBound, nil)
		}
		if terminal(r.Status) {
			return refuse(terminalRun, nil)
		}
		if r.Origin.WorkflowName == "" {
			return refuse(noAdmission, nil)
		}
		if r.Origin.WorkflowCreateResult == result {
			return unchanged{}
		}
		if r.Origin.WorkflowCreateResult != (model.WorkflowCreateResult{}) {
			return refuse(workflowBound, nil)
		}
		r.Origin.WorkflowCreateResult = result
		_, err = tx.ExecContext(ctx, `UPDATE runs SET origin=? WHERE id=?`, encode(r.Origin), r.ID)
		return databaseError(err)
	})
}
