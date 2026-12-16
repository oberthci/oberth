package fake

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldRecord(ctx context.Context, q stateport.HoldAction) (model.HoldRecord, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	record := model.HoldRecord{HeldNotice: model.HeldNotice{RunID: q.RunID, Step: q.Step, NodeID: q.NodeID, PodUID: q.PodUID, Generation: q.Cycle.Generation}}
	if err := f.before(ctx, "HoldRecord", false); err != nil {
		return record, err
	}
	count := 0
	for _, row := range f.data.audits {
		if row.ResourceID != q.RunID || row.ResourceType != "run" || row.Action != "run.assist" {
			continue
		}
		var audit stateport.HoldAudit
		if err := json.Unmarshal([]byte(row.Details), &audit); err != nil {
			return record, err
		}
		if !sameHoldRecord(audit, q) {
			continue
		}
		count++
		if count > 4096 {
			return record, runProblem("invalid_input")
		}
		stateport.ObserveHoldRecord(&record, audit, row.CreatedAt, row.Actor)
	}
	return record, nil
}

func sameHoldRecord(a stateport.HoldAudit, q stateport.HoldAction) bool {
	if a.Cycle == nil {
		return false
	}
	return a.NodeID == q.NodeID && a.PodUID == q.PodUID && a.Cycle.Generation == q.Cycle.Generation && a.Cycle.NativeUID == q.Cycle.NativeUID
}
