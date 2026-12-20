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
	a, ok := readReleaseAudit(row, q.RunID)
	if !ok {
		return a, false
	}
	return a, a.NodeID == q.NodeID && a.PodUID == q.PodUID && a.Cycle.NativeUID == q.Cycle.NativeUID && (q.Cycle.Generation == 0 || a.Cycle.Generation == q.Cycle.Generation)
}

func (m *runMemory) applyHoldCycle(r *stateport.Run, actor string, q stateport.HoldAction) error {
	if r.Origin.NativeUID() != q.Cycle.NativeUID {
		return runProblem(publicerr.Conflict)
	}
	switch q.Cycle.Operation {
	case "abandon", "abandon_ack":
		return m.releaseHoldCycle(r, actor, q)
	}
	if runTerminal(*r) || (q.Cycle.OpensCycle() && m.hasHoldOfferEnding(q, "lost")) {
		return runProblem(publicerr.Conflict)
	}
	return applyAssistCycle(r, actor, q, m.now)
}

func (m *runMemory) releaseHoldCycle(r *stateport.Run, actor string, q stateport.HoldAction) error {
	state := m.holdRelease(q)
	if q.Cycle.Operation == "abandon_ack" {
		switch state {
		case "released":
			return noRunChange{}
		case "pending":
			if !m.hasHoldOfferEnding(q, "canceled") && !m.hasHoldOfferEnding(q, "lost") {
				return nil
			}
		}
		return runProblem(publicerr.Conflict)
	}
	if state == "released" {
		return stateport.CheckHoldRelease(state)
	}
	if runTerminal(*r) {
		return runProblem(publicerr.Conflict)
	}
	if state == "pending" {
		index := memoryHoldCycle(r, q)
		if index < 0 || stateport.CheckAssistCycleOpen(r.Assistance.Cycles[index]) != nil {
			return noRunChange{}
		}
	}
	return applyAssistCycle(r, actor, q, m.now)
}

func (m *runMemory) hasHoldOfferEnding(q stateport.HoldAction, outcome string) bool {
	for _, row := range m.audits {
		a, ok := releaseAudit(row, q)
		if ok && a.Step == q.Step && a.Kind == "offer" && a.Cycle.Outcome == outcome {
			return true
		}
	}
	return false
}

func (f *Runs) HoldReleased(ctx context.Context, runID string, step *string, nativeUID string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "HoldReleased", false); err != nil {
		return false, err
	}
	for _, row := range f.data.audits {
		a, ok := readReleaseAudit(row, runID)
		if !ok {
			continue
		}
		if (step == nil || a.Step == *step) && a.Cycle.NativeUID == nativeUID && a.Cycle.Operation == "abandon_ack" {
			return true, nil
		}
	}
	return false, nil
}

func readReleaseAudit(row model.AuditAction, runID string) (stateport.HoldAudit, bool) {
	var a stateport.HoldAudit
	if row.ResourceID != runID || row.ResourceType != "run" || row.Action != "run.assist" {
		return a, false
	}
	if json.Unmarshal([]byte(row.Details), &a) != nil || a.Cycle == nil {
		return a, false
	}
	return a, true
}
