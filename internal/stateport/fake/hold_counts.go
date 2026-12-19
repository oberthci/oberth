package fake

import (
	"context"
	"encoding/json"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) HoldCounts(ctx context.Context, id string) (*model.HoldCounts, error) {
	r, err := f.Run(ctx, id)
	if err != nil {
		return nil, err
	}
	facts := stateport.AssistStatsRun{Run: r, Cycles: r.Assistance.Cycles}
	for _, row := range f.Audits() {
		if row.ResourceID != id || row.ResourceType != "run" || row.Action != "run.assist" {
			continue
		}
		a := stateport.AssistStatsAudit{At: row.CreatedAt}
		if err = json.Unmarshal([]byte(row.Details), &a.HoldAudit); err != nil {
			return nil, err
		}
		facts.Audits = append(facts.Audits, a)
	}
	f.mu.Lock()
	for _, event := range f.data.events {
		if event.RunID != id || event.Kind != string(model.EventRunHoldEnded) {
			continue
		}
		var end model.HoldEnd
		if err = json.Unmarshal(event.Data, &end); err != nil {
			f.mu.Unlock()
			return nil, err
		}
		facts.HoldEnds = append(facts.HoldEnds, end)
	}
	f.mu.Unlock()
	if len(facts.HoldEnds) > stateport.AssistStatsRowCap || len(facts.Cycles) > stateport.AssistStatsRowCap || len(facts.Audits) > stateport.AssistStatsRowCap {
		return nil, nil
	}
	counts, err := stateport.RunHoldCounts(ctx, facts)
	if err != nil {
		return nil, err
	}
	return &counts, nil
}
