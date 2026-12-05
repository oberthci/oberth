package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) RefuseHold(ctx context.Context, a stateport.Action, q stateport.HoldRefusal) error {
	return f.movingChange(ctx, "RefuseHold", nil, func(m *runMemory) error {
		if _, ok := m.runs[q.RunID]; !ok {
			return runProblem(publicerr.NotFound)
		}
		if a.Actor == "" || publicerr.CheckMessage(q.Reason, 80) != nil {
			return runProblem(publicerr.InvalidInput)
		}
		v := stateport.HoldAudit{Kind: "refusal", Step: q.Step, Reason: q.Reason, RefusalReason: q.Reason}
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: q.RunID, Details: jsonValue(v)})
		return nil
	})
}
