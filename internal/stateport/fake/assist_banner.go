package fake

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) AssistBanner(ctx context.Context, q stateport.HoldAction) (string, error) {
	c, err := f.AssistCycle(ctx, q)
	if err != nil {
		return "", err
	}
	var audits []stateport.HoldAudit
	for _, row := range f.Audits() {
		var a stateport.HoldAudit
		if row.ResourceID == q.RunID && row.Action == "run.assist" && json.Unmarshal([]byte(row.Details), &a) == nil && a.NodeID == q.NodeID && a.PodUID == q.PodUID && a.Cycle != nil && a.Cycle.Generation == q.Cycle.Generation {
			audits = append(audits, a)
		}
	}
	if len(audits) > stateport.MaxAssistLogAudits {
		audits = audits[len(audits)-stateport.MaxAssistLogAudits:]
	}
	return stateport.AssistBanner(c, audits), nil
}
