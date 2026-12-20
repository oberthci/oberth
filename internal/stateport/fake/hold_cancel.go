package fake

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (m *runMemory) cancelHoldOffers(ctx context.Context, a stateport.Action, r stateport.Run, input stateport.RunCancellation) (int, error) {
	f := stateport.AssistStatsRun{Run: r, Cycles: r.Assistance.Cycles}
	for _, row := range m.audits {
		if row.ResourceID != r.ID || row.ResourceType != "run" || row.Action != "run.assist" {
			continue
		}
		var v stateport.AssistStatsAudit
		if err := json.Unmarshal([]byte(row.Details), &v.HoldAudit); err != nil {
			return 0, err
		}
		f.Audits = append(f.Audits, v)
	}
	holds, err := cancelOfferSnapshot(ctx, f)
	if err != nil {
		return 0, err
	}
	for _, h := range holds {
		h.SupersededBy = input.SupersededBy
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(h)})
		q := stateport.CancelHoldAction(r.ID, h)
		record, err := memoryHoldRecord(m.audits, q, true)
		if err != nil {
			return 0, err
		}
		event, err := stateport.CancelledHoldEvent(r, record, memoryHoldParticipants(m.audits, q), m.now)
		if err != nil {
			return 0, err
		}
		if _, exists := m.dedupe[event.Dedupe]; !exists {
			if err := m.appendEvents([]stateport.EventWrite{event}); err != nil {
				return 0, err
			}
		}
	}
	return len(holds), nil
}

func cancelOfferSnapshot(ctx context.Context, f stateport.AssistStatsRun) ([]stateport.HoldAudit, error) {
	var snapshot stateport.CancelHoldSnapshot
	for _, a := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		snapshot.AddAudit(a.HoldAudit, f.Run.Origin.NativeUID())
	}
	for _, c := range f.Cycles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		snapshot.AddCycle(c)
	}
	for _, a := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		snapshot.Close(a.HoldAudit)
	}
	return snapshot.Holds(ctx)
}
