package fake

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) AssistCycle(ctx context.Context, q stateport.HoldAction) (model.AssistCycle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "AssistCycle", false); err != nil {
		return model.AssistCycle{}, err
	}
	for _, c := range f.data.runs[q.RunID].Clone().Assistance.Cycles {
		if c.NodeID == q.NodeID && c.PodUID == q.PodUID && c.Generation == q.Cycle.Generation {
			return c, nil
		}
	}
	return model.AssistCycle{}, runProblem(publicerr.NotFound)
}
func (f *Runs) OpenAssistCycle(ctx context.Context, id, node string) (model.AssistCycle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "OpenAssistCycle", false); err != nil {
		return model.AssistCycle{}, err
	}
	for _, c := range f.data.runs[id].Clone().Assistance.Cycles {
		if c.NodeID == node && c.Outcome == "open" {
			return c, nil
		}
	}
	return model.AssistCycle{}, nil
}
