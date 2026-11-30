package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) AssistCycle(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, error) {
	c, err := scanAssistCycle(s.readers.QueryRowContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? AND node_id=? AND pod_uid=? AND hold_generation=?`, q.RunID, q.NodeID, q.PodUID, q.Cycle.Generation))
	return c, databaseError(err)
}

// OpenAssistCycle uses the one-open-cycle-per-node index, never the history prefix.
func (s *Store) OpenAssistCycle(ctx context.Context, id, node string) (model.AssistCycle, error) {
	c, err := scanAssistCycle(s.readers.QueryRowContext(ctx, `SELECT `+assistCycleColumns+` FROM assist_cycles WHERE run_id=? AND node_id=? AND outcome='open'`, id, node))
	if errors.Is(err, sql.ErrNoRows) {
		return model.AssistCycle{}, nil
	}
	return c, databaseError(err)
}
