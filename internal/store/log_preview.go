package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/publicerr"
)

// LogProtected distinguishes affirmative blockers from unknown eligibility.
// An archive without a retained run is unknown, never reclaimable.
func (s *Store) LogProtected(ctx context.Context, id string) (bool, error) {
	reason, err := s.LogProtection(ctx, id)
	if err != nil {
		if publicerr.Classify(err).Code() == publicerr.NotFound {
			return false, nil
		}
		return false, err
	}
	return reason != archiveEligibilityUnknown, nil
}

// LogProtection reports current durable blockers through the existing retention
// owner. It grants no authority to delete, even when no current blocker exists.
func (s *Store) LogProtection(ctx context.Context, id string) (string, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return "", databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	r, err := readRun(ctx, tx, id, false)
	if err != nil {
		return "", err
	}
	return retainedLogProtection(ctx, tx, r)
}
