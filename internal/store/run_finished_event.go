package store

import (
	"context"
	"database/sql"

	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Store) writeMissingRunFinished(ctx context.Context, tx *sql.Tx, run stateport.Run, events []stateport.EventWrite) error {
	event, ok := stateport.MissingRunFinished(run, events)
	if !ok {
		return nil
	}
	_, err := s.insertEvent(ctx, tx, event)
	return err
}
