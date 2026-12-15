package store

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

// HoldResumed reads dispatch intent for one exact helper generation from its audit.
func (s *Store) HoldResumed(ctx context.Context, q stateport.HoldAction) (bool, error) {
	var resumed bool
	err := s.readers.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.NativeUID')=? AND json_extract(details,'$.Cycle.Generation')=?
 AND json_extract(details,'$.Cycle.Operation')='resume')`, q.RunID, q.NodeID, q.PodUID, q.Cycle.NativeUID, q.Cycle.Generation).Scan(&resumed)
	return resumed, databaseError(err)
}
