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
	cycles := h.Cycles
	h.Cycles = nil
	for _, c := range cycles {
		if c.Sequence > after && len(h.Cycles) < limit {
			h.Cycles = append(h.Cycles, c)
		}
	}
	return h, nil
}
