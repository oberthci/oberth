package stateport

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
)

// recordedHolds is the union for offer accounting only. Receipts confer no
// pickup, intervention, patch, timing or retention semantics on a run.
func (f AssistStatsRun) recordedHolds(ctx context.Context) ([]model.AssistCycle, error) {
	holds := map[statsCycleKey]model.AssistCycle{}
	for _, a := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.Kind != "offer" || a.Cycle == nil {
			continue
		}
		c := model.AssistCycle{Step: a.Step, NodeID: a.NodeID, PodUID: a.PodUID, NativeUID: a.Cycle.NativeUID, Generation: a.Cycle.Generation, Outcome: a.Cycle.Outcome}
		key := statsKey(c)
		if old, ok := holds[key]; !ok || !HoldOfferRecorded(old.Outcome, c.Outcome) {
			holds[key] = c
		}
	}
	// An actual cycle supplies action outcomes when both describe the same hold.
	for _, c := range f.Cycles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		holds[statsKey(c)] = c
	}
	out := make([]model.AssistCycle, 0, len(holds))
	for _, c := range holds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}
