package store

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
)

// HoldEndRecorded reads end evidence for a bound native container attempt.
func (s *Store) HoldEndRecorded(ctx context.Context, q stateport.HoldEndQuery) (bool, error) {
	if q.Generation < 0 {
		return false, databaseError(ctx.Err())
	}
	var restart any
	if q.RestartCount != 0 {
		restart = q.RestartCount
	}
	args := []any{q.RunID, q.NodeID, q.PodUID, q.NativeUID, restart, q.ResumeObserved}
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
 OR (json_extract(details,'$.Cycle.Operation')='resume' AND (NOT ? OR EXISTS(
   SELECT 1 FROM assist_cycles c
   WHERE c.run_id=audit.resource_id AND c.node_id=json_extract(audit.details,'$.NodeID')
   AND c.pod_uid=json_extract(audit.details,'$.PodUID') AND c.native_uid=json_extract(audit.details,'$.Cycle.NativeUID')
   AND c.hold_generation=json_extract(audit.details,'$.Cycle.Generation')
   AND c.finished_at IS NOT NULL AND c.outcome='passed' AND c.exit_code=0))))`+generation+`)`, args...).Scan(&recorded)
	return recorded, databaseError(err)
}
