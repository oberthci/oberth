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
	var failure *stateport.HoldAudit
	for _, row := range f.Audits() {
		if a, ok := bannerAudit(row, q); ok {
			audits = append(audits, a)
			if (a.Cycle.Operation == "resume" || a.Cycle.Operation == "reserve") && a.FailedExit != nil {
				failure = &a
			}
		}
	}
	if len(audits) > stateport.MaxAssistLogAudits+1 {
		audits = audits[len(audits)-stateport.MaxAssistLogAudits-1:]
		if failure != nil && failure.ID < audits[0].ID {
			audits = append([]stateport.HoldAudit{*failure}, audits...)
		}
	}
	return c, stateport.AssistBanner(c, audits), nil
}

func bannerAudit(row model.AuditAction, q stateport.HoldAction) (stateport.HoldAudit, bool) {
	var a stateport.HoldAudit
	ok := row.ResourceID == q.RunID && row.Action == "run.assist" && json.Unmarshal([]byte(row.Details), &a) == nil && a.NodeID == q.NodeID && a.PodUID == q.PodUID && a.Cycle != nil && a.Cycle.Generation == q.Cycle.Generation && a.Cycle.NativeUID == q.Cycle.NativeUID
	a.ID, a.Actor = row.ID, row.Actor
	return a, ok
}
