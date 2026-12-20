package store

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
)

const unclaimedHoldsSQL = `SELECT CAST(h.key AS INTEGER) FROM json_each(?) h
 WHERE NOT EXISTS (SELECT 1 FROM assist_cycles c
   WHERE c.run_id=? AND c.node_id=h.value->>0 AND c.pod_uid=h.value->>1
     AND c.hold_generation=h.value->>2 AND c.native_uid=?
     AND (c.actor<>'' OR c.outcome<>'open'))
 AND NOT EXISTS (SELECT 1 FROM audit INDEXED BY assist_audit_cycle
   WHERE resource_type='run' AND action='run.assist' AND resource_id=?
     AND json_extract(details,'$.NodeID')=h.value->>0 AND json_extract(details,'$.PodUID')=h.value->>1
     AND json_extract(details,'$.Cycle.Generation')=h.value->>2 AND json_extract(details,'$.Cycle.NativeUID')=?
     AND json_extract(details,'$.Cycle.Operation') IN ('abandon','abandon_ack'))
 AND NOT EXISTS (SELECT 1 FROM events WHERE dedupe=h.value->>3)`

func (s *Store) UnclaimedHolds(ctx context.Context, run, uid string, candidates []model.HeldNotice) ([]int, error) {
	keys := make([][4]any, len(candidates))
	for i, h := range candidates {
		keys[i] = [4]any{h.NodeID, h.PodUID, h.Generation, h.EndEventKey()}
	}
	rows, err := s.readers.QueryContext(ctx, unclaimedHoldsSQL, encode(keys), run, uid, run, uid)
	if err != nil {
		return nil, databaseError(err)
	}
	defer rows.Close()
	var indices []int
	for rows.Next() {
		var index int
		if err := rows.Scan(&index); err != nil {
			return nil, databaseError(err)
		}
		indices = append(indices, index)
	}
	return indices, databaseError(rows.Err())
}
