package store

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

// HoldEndRecorded reads end intent for a bound native container attempt.
func (s *Store) HoldEndRecorded(ctx context.Context, q stateport.HoldEndQuery) (bool, error) {
	if q.Generation < 0 {
		return false, databaseError(ctx.Err())
	}
	var restart any
	if q.RestartCount != 0 {
		restart = q.RestartCount
	}
	args := []any{q.RunID, q.NodeID, q.PodUID, q.NativeUID, restart, q.ReleaseOnly}
	generation := " AND json_extract(details,'$.Cycle.Generation')>0"
	if q.Generation > 0 {
		generation = " AND json_extract(details,'$.Cycle.Generation')=?"
		args = append(args, q.Generation)
	}
	var recorded bool
	err := s.readers.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit INDEXED BY assist_audit_cycle
 WHERE resource_type='run' AND action='run.assist' AND resource_id=?
 AND json_extract(details,'$.NodeID')=? AND json_extract(details,'$.PodUID')=?
 AND json_extract(details,'$.Cycle.NativeUID')=?
 AND json_extract(details,'$.Cycle.RestartCount') IS ?
 AND (json_extract(details,'$.Cycle.Operation') IN ('abandon','abandon_ack')
 OR (NOT ? AND json_extract(details,'$.Cycle.Operation')='resume'))`+generation+`)`, args...).Scan(&recorded)
	return recorded, databaseError(err)
}
