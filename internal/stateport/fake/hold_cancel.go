package fake

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (m *runMemory) cancelHoldOffers(ctx context.Context, a stateport.Action, r stateport.Run, input stateport.RunCancellation) (int, error) {
	f := stateport.AssistStatsRun{Cycles: r.Assistance.Cycles}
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
	holds, err := stateport.CancelHoldOffers(ctx, f)
	if err != nil {
		return 0, err
	}
	for _, h := range holds {
		h.SupersededBy = input.SupersededBy
		m.appendAudit(model.AuditAction{Actor: a.Actor, Action: "run.assist", ResourceType: "run", ResourceID: r.ID, Details: jsonValue(h)})
	}
	return len(holds), nil
}
