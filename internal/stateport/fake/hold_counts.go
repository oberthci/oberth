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
	facts.HoldEnds, err = f.holdCountEnds(id)
	if err != nil {
		return nil, err
	}
	if len(facts.HoldEnds) > stateport.AssistStatsRowCap || len(facts.Cycles) > stateport.AssistStatsRowCap || len(facts.Audits) > stateport.AssistStatsRowCap {
		return nil, nil
	}
	counts, err := stateport.RunHoldCounts(ctx, facts)
	if err != nil {
		return nil, err
	}
	return &counts, nil
}

func (f *Runs) holdCountEnds(id string) ([]model.HoldEnd, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ends []model.HoldEnd
	for _, event := range f.data.events {
		if event.RunID != id || event.Kind != string(model.EventRunHoldEnded) {
			continue
		}
		var end model.HoldEnd
		if err := json.Unmarshal(event.Data, &end); err != nil {
			return nil, err
		}
		ends = append(ends, end)
	}
	return ends, nil
}
