package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"time"
)

func (f *Runs) Assist(ctx context.Context, a stateport.Action, q stateport.HoldAction) error {
	if !q.Valid() || a.Actor == "" {
		return runProblem(publicerr.InvalidInput)
	}
	return f.movingChange(ctx, "Assist", a.Events, func(m *runMemory) error { return m.assist(a, q) })
}

func (m *runMemory) assist(a stateport.Action, q stateport.HoldAction) error {
	r, ok := m.runs[q.RunID]
	if !ok {
		return runProblem(publicerr.NotFound)
	}
	if r.Revision != q.Revision {
		return runProblem(publicerr.Conflict)
	}
	if !r.Origin.AssistRequested {
		return runProblem(publicerr.Forbidden)
	}
	if !stateport.NativePlanPath(r.Admission.Plan, q.Step) {
		return runProblem(publicerr.InvalidInput)
	}
	r = r.Clone()
	if q.Cycle != nil {
		if err := applyAssistCycle(&r, a.Actor, q, m.now); err != nil {
			return err
		}
	}
	if q.Kind == "exec" {
		r.Origin.Assisted = true
	}
	if q.Kind == "abandon" {
		abandonMemoryCycles(&r, q, m.now)
	}
	r.Revision++
	m.runs[r.ID] = r.Clone()
	m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(q.Audit(a.Reason))})
	return nil
}

func abandonMemoryCycles(r *stateport.Run, q stateport.HoldAction, at time.Time) {
	for i := range r.Assistance.Cycles {
		c := &r.Assistance.Cycles[i]
		if c.NodeID == q.NodeID && c.PodUID == q.PodUID && c.Outcome == "open" {
			c.Outcome, c.FinishedAt = "abandoned", new(at)
		}
	}
}
