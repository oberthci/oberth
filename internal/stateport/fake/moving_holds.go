package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if !q.Valid() || (q.Kind != "offer" && a.Actor == "") || (q.Kind == "offer" && (a.Actor != "" || a.Reason != "" || len(a.Events) != 0)) {
		return runProblem(publicerr.InvalidInput)
	}
	return f.movingChange(ctx, "Assist", a.Events, func(m *runMemory) error { return m.assist(a, q) })
}

func (m *runMemory) assist(a stateport.Action, q stateport.HoldAction) error {
	r, ok := m.runs[q.RunID]
	if !ok {
		return runProblem(publicerr.NotFound)
	}
	if r.Revision != q.Revision && q.Cycle.Operation != "abandon_ack" {
		return runProblem(publicerr.Conflict)
	}
	if !r.Origin.AssistRequested {
		return runProblem(publicerr.Forbidden)
	}
	if !stateport.NativePlanPath(r.Admission.Plan, q.Step) {
		return runProblem(publicerr.InvalidInput)
	}
	if q.Kind == "offer" {
		return m.holdOffer(r, q)
	}
	if q.RefusalReason != "" && m.recentHoldRefusal(a.Actor, stateport.HoldRefusal{RunID: q.RunID, Step: q.Step, Reason: q.RefusalReason}) {
		return noRunChange{}
	}
	r = r.Clone()
	if err := m.applyHoldCycle(&r, a.Actor, q); err != nil {
		return err
	}
	r.Revision++
	m.runs[r.ID] = r.Clone()
	m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(q.Audit(a.Reason))})
	return nil
}
