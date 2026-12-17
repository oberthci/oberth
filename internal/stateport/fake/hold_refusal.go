package fake

import (
	"context"
	"encoding/json"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) RefuseHold(ctx context.Context, a stateport.Action, q stateport.HoldRefusal) error {
	return f.movingChange(ctx, "RefuseHold", nil, func(m *runMemory) error {
		if _, ok := m.runs[q.RunID]; !ok {
			return runProblem(publicerr.NotFound)
		}
		if a.Actor == "" || !q.Valid() {
			return runProblem(publicerr.InvalidInput)
		}
		if m.recentHoldRefusal(a.Actor, q) {
			return noRunChange{}
		}
		v := q.Audit()
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: q.RunID, Details: jsonValue(v)})
		return nil
	})
}

func (m *runMemory) recentHoldRefusal(actor string, q stateport.HoldRefusal) bool {
	for i := len(m.audits) - 1; i >= 0; i-- {
		row := m.audits[i]
		if row.ResourceType != "run" || row.Action != "run.assist" || row.ResourceID != q.RunID || !q.Reported && row.Actor != actor {
			continue
		}
		if !sameHoldRefusal(row.Details, q) {
			continue
		}
		age := m.now.Sub(row.CreatedAt)
		return q.Reported || age >= 0 && age < time.Minute
	}
	return false
}

func sameHoldRefusal(raw string, q stateport.HoldRefusal) bool {
	var v stateport.HoldAudit
	if json.Unmarshal([]byte(raw), &v) != nil || v.Step != q.Step || v.RefusalReason != q.Reason || v.NodeID != q.NodeID || v.PodUID != q.PodUID || v.Reported != q.Reported {
		return false
	}
	generation, native := int64(0), ""
	if v.Cycle != nil {
		generation, native = v.Cycle.Generation, v.Cycle.NativeUID
	}
	if generation != q.Generation || native != q.NativeUID {
		return false
	}
	return true
}
