package store

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

// HoldEndRecorded reads end intent for one exact container/helper attempt.
func (s *Store) HoldEndRecorded(ctx context.Context, q stateport.HoldAction) (bool, error) {
	if q.Cycle == nil || q.Cycle.Generation < 1 {
		return false, databaseError(ctx.Err())
	}
	var resumed bool
	err := s.readers.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.NativeUID')=? AND json_extract(details,'$.Cycle.Generation')=?
 AND json_extract(details,'$.Cycle.RestartCount') IS json_extract(?,'$.RestartCount')
 AND json_extract(details,'$.Cycle.Operation') IN ('resume','abandon','abandon_ack'))`, q.RunID, q.NodeID, q.PodUID, q.Cycle.NativeUID, q.Cycle.Generation, encode(q.Cycle)).Scan(&resumed)
	return resumed, databaseError(err)
}
