package fake

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldRelease(ctx context.Context, q stateport.HoldAction) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "HoldRelease", false); err != nil {
		return "", err
	}
	return f.data.holdRelease(q), nil
}
func (m *runMemory) holdRelease(q stateport.HoldAction) string {
	for i := len(m.audits) - 1; i >= 0; i-- {
		row := m.audits[i]
		a, ok := releaseAudit(row, q)
		if !ok {
			continue
		}
		switch a.Cycle.Operation {
		case "abandon":
			return "pending"
		case "abandon_ack":
			return "released"
		}
	}
	return ""
}

func releaseAudit(row model.AuditAction, q stateport.HoldAction) (stateport.HoldAudit, bool) {
	var a stateport.HoldAudit
	if row.ResourceID != q.RunID || row.ResourceType != "run" || row.Action != "run.assist" {
		return a, false
	}
	if json.Unmarshal([]byte(row.Details), &a) != nil || a.Cycle == nil {
		return a, false
	}
	return a, a.NodeID == q.NodeID && a.PodUID == q.PodUID && a.Cycle.NativeUID == q.Cycle.NativeUID && a.Cycle.Generation == q.Cycle.Generation
}

func (m *runMemory) applyHoldCycle(r *stateport.Run, actor string, q stateport.HoldAction) error {
	if r.Origin.NativeUID() != q.Cycle.NativeUID || runTerminal(*r) {
		return runProblem(publicerr.Conflict)
	}
	switch q.Cycle.Operation {
	case "abandon":
		switch state := m.holdRelease(q); state {
		case "pending":
			index := memoryHoldCycle(r, q)
			if index < 0 || stateport.CheckAssistCycleOpen(r.Assistance.Cycles[index]) != nil {
				return noRunChange{}
			}
		case "released":
			return stateport.CheckHoldRelease(state)
		}
	case "abandon_ack":
		switch m.holdRelease(q) {
		case "released":
			return noRunChange{}
		case "pending":
			return nil
		default:
			return runProblem(publicerr.Conflict)
		}
	}
	return applyAssistCycle(r, actor, q, m.now)
}
