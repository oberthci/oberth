package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// HoldCounts omits unavailable optional counters instead of blocking inspection.
func (s *Store) HoldCounts(ctx context.Context, id string) (*model.HoldCounts, error) {
	tx, err := s.readers.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, databaseError(err)
	}
	defer func() { _ = tx.Rollback() }()
	f := stateport.AssistStatsRun{}
	f.Run.ID = id
	read := statsRead{tx: tx}
	for _, load := range []func(context.Context, *stateport.AssistStatsRun) error{read.cycles, read.audits, read.holdEnds} {
		if err = load(ctx, &f); err != nil {
			if errors.Is(err, errStatsBudget) {
				return nil, nil
			}
			return nil, err
		}
	}
	if len(f.HoldEnds) > 0 {
		var origin []byte
		if err := tx.QueryRowContext(ctx, `SELECT origin FROM runs WHERE id=?`, id).Scan(&origin); err != nil {
			return nil, databaseError(err)
		}
		if err := json.Unmarshal(origin, &f.Run.Origin); err != nil {
			return nil, undecodable(runRecord, err)
		}
	}
	counts, err := stateport.RunHoldCounts(ctx, f)
	if err != nil {
		return nil, err
	}
	return &counts, nil
}
