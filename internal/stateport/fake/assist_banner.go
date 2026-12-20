package fake

import (
	"context"
	"encoding/json"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) AssistBanner(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, string, error) {
	c, err := f.AssistCycle(ctx, q)
	if err != nil {
		return c, "", err
	}
	var audits []stateport.HoldAudit
	for _, row := range f.Audits() {
		if a, ok := bannerAudit(row, q); ok {
			audits = append(audits, a)
		}
	}
	return c, stateport.AssistBanner(c, audits, q.Cycle.FixSHA), nil
}

func bannerAudit(row model.AuditAction, q stateport.HoldAction) (stateport.HoldAudit, bool) {
	var a stateport.HoldAudit
	ok := row.ResourceID == q.RunID && row.Action == "run.assist" && json.Unmarshal([]byte(row.Details), &a) == nil && a.NodeID == q.NodeID && a.PodUID == q.PodUID && a.Cycle != nil && a.Cycle.Generation == q.Cycle.Generation && a.Cycle.NativeUID == q.Cycle.NativeUID
	a.ID, a.Actor = row.ID, row.Actor
	return a, ok
}
