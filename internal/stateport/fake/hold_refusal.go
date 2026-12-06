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
		v := stateport.HoldAudit{Kind: "refusal", Step: q.Step, Reason: q.Reason, RefusalReason: q.Reason}
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: q.RunID, Details: jsonValue(v)})
		return nil
	})
}

func (m *runMemory) recentHoldRefusal(actor string, q stateport.HoldRefusal) bool {
	for i := len(m.audits) - 1; i >= 0; i-- {
		row := m.audits[i]
		if row.ResourceType != "run" || row.Action != "run.assist" || row.ResourceID != q.RunID || row.Actor != actor {
			continue
		}
		var v stateport.HoldAudit
		if json.Unmarshal([]byte(row.Details), &v) != nil || v.Step != q.Step || v.RefusalReason != q.Reason {
			continue
		}
		age := m.now.Sub(row.CreatedAt)
		return age >= 0 && age < time.Minute
	}
	return false
}
