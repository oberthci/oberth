package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (f *Runs) RecordHoldLoss(ctx context.Context, h model.LiveHold) error {
	if h.NativeUID == "" || h.NodeID == "" || !stepmodel.HoldLossReason(h.LossCause) {
		return runProblem(publicerr.InvalidInput)
	}
	return f.movingChange(ctx, "RecordHoldLoss", nil, func(m *runMemory) error {
		r, ok := m.runs[h.RunID]
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		if r.Origin.NativeUID() != h.NativeUID || !r.Origin.AssistRequested || r.Status == stepmodel.RunCancelled {
			return noRunChange{}
		}
		a := memoryHoldLossCandidate(m.audits, h)
		if a.Cycle == nil {
			return noRunChange{}
		}
		return m.recordHoldLoss(r, stateport.LostHoldOffer(a, h.LossCause), h)
	})
}

func memoryHoldLossCandidate(rows []model.AuditAction, h model.LiveHold) stateport.HoldAudit {
	var best stateport.HoldAudit
	for i := len(rows) - 1; i >= 0; i-- {
		a, ok := readReleaseAudit(rows[i], h.RunID)
		if !ok || !opensLostHold(a, h) {
			continue
		}
		if h.PodUID == "" {
			return a
		}
		if best.Cycle == nil || best.Cycle.Generation < a.Cycle.Generation {
			best = a
		}
	}
	return best
}

func opensLostHold(a stateport.HoldAudit, h model.LiveHold) bool {
	if a.NodeID != h.NodeID || a.Cycle.NativeUID != h.NativeUID {
		return false
	}
	if h.PodUID != "" && (a.PodUID != h.PodUID || a.Cycle.RestartCount != h.RestartCount) {
		return false
	}
	if h.Generation != 0 && a.Cycle.Generation != h.Generation {
		return false
	}
	return a.Kind == "offer" && a.Cycle.Outcome == "" || a.Cycle.OpensCycle()
}

func (m *runMemory) recordHoldLoss(r stateport.Run, a stateport.HoldAudit, h model.LiveHold) error {
	q := stateport.CancelHoldAction(r.ID, a)
	if m.holdRelease(q) != "" || memoryHoldClosed(m.audits, q) {
		return noRunChange{}
	}
	record, err := memoryHoldRecord(m.audits, q, false)
	if err != nil {
		return err
	}
	at := h.End.UTC()
	if at.IsZero() {
		at = m.now
	}
	event, err := stateport.HoldEndEvent(r, model.HoldEnd{Outcome: "lost", Reason: h.LossCause, ExitCode: h.LastExit, Participants: memoryHoldParticipants(m.audits, q), At: at}, record)
	if err != nil {
		return err
	}
	if _, exists := m.dedupe[event.Dedupe]; exists {
		return noRunChange{}
	}
	if err = m.appendEvents([]stateport.EventWrite{event}); err != nil {
		return err
	}
	m.appendAudit(model.AuditAction{Actor: "native", Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(a)})
	r = r.Clone()
	if i := memoryHoldCycle(&r, q); i >= 0 {
		c := &r.Assistance.Cycles[i]
		if c.Outcome == "open" {
			c.Outcome, c.Cause, c.Exit, c.FinishedAt = "lost", "", nil, &at
			r.Revision++
			m.runs[r.ID] = r
		}
	}
	return nil
}

func memoryHoldClosed(rows []model.AuditAction, q stateport.HoldAction) bool {
	for _, row := range rows {
		if a, ok := releaseAudit(row, q); ok && a.ClosesBeforeLoss() {
			return true
		}
	}
	return false
}
