package fake

import (
	"context"
	"encoding/json"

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
		fold := m.recentHoldRefusal(a.Actor, q)
		if fold.ReasonSeen && fold.AttemptSeen {
			return noRunChange{}
		}
		m.appendHoldRefusal(a.Actor, q.RunID, q.Audit(), fold.ReasonSeen)
		return nil
	})
}

func (m *runMemory) appendHoldRefusal(actor, run string, audit stateport.HoldAudit, folded bool) {
	audit.FoldedRefusal = folded
	m.appendAudit(model.AuditAction{Actor: actor, Action: "run.assist", ResourceType: "run", ResourceID: run, Details: jsonValue(audit)})
}

func (m *runMemory) recentHoldRefusal(actor string, q stateport.HoldRefusal) stateport.HoldRefusalFold {
	var fold stateport.HoldRefusalFold
	for i := len(m.audits) - 1; i >= 0; i-- {
		row := m.audits[i]
		if row.ResourceType != "run" || row.Action != "run.assist" || row.ResourceID != q.RunID || !q.Reported && row.Actor != actor {
			continue
		}
		var v stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &v) != nil || !sameHoldRefusal(v, q) {
			continue
		}
		fold.Observe(q, v, m.now.Sub(row.CreatedAt))
		if fold.ReasonSeen && fold.AttemptSeen {
			break
		}
	}
	return fold
}

func sameHoldRefusal(v stateport.HoldAudit, q stateport.HoldRefusal) bool {
	if v.Step != q.Step || v.RefusalReason != q.Reason || v.NodeID != q.NodeID || v.PodUID != q.PodUID || v.Reported != q.Reported {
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
