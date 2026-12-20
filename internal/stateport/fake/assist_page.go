package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (f *Runs) AssistHistory(ctx context.Context, id string, after int64, limit int) (model.AssistHistory, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "AssistHistory", false); err != nil {
		return model.AssistHistory{}, err
	}
	if after < 0 || limit < 1 || limit > 200 {
		return model.AssistHistory{}, runProblem(publicerr.InvalidInput)
	}
	h := f.data.runs[id].Assistance.Clone()
	assistStepOutcomes(&h)
	cycles := h.Cycles
	h.LatestCycles = latestAssistCycles(cycles)
	h.Cycles = nil
	for _, c := range cycles {
		if c.Sequence > after && len(h.Cycles) < limit {
			h.Cycles = append(h.Cycles, c)
		}
	}
	return h, nil
}

func assistStepOutcomes(h *model.AssistHistory) {
	h.StepOutcomes = nil
	h.StepCycles = nil
	if len(h.Cycles) > 0 {
		h.StepOutcomes = map[string]string{}
		h.StepCycles = map[string]model.AssistCycle{}
	}
	for _, c := range h.Cycles {
		h.StepOutcomes[c.Step] = c.Outcome
		h.StepCycles[c.Step] = model.AssistCycle{Step: c.Step, NativeUID: c.NativeUID, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation, StartedAt: c.StartedAt, Outcome: c.Outcome}
	}
}

func latestAssistCycles(cycles []model.AssistCycle) map[string]model.AssistCycle {
	latest := map[string]model.AssistCycle{}
	for _, c := range cycles {
		if c.Actor != "" && c.Sequence > latest[c.Step].Sequence {
			c.FinishedAt, c.Exit, c.Patch.Files = nil, nil, nil
			latest[c.Step] = c
		}
	}
	return latest
}
