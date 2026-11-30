package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
)

func (f *Runs) AssistPatchHead(ctx context.Context, id string) (model.AssistCycle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "AssistPatchHead", false); err != nil {
		return model.AssistCycle{}, err
	}
	r := f.data.runs[id].Clone()
	p := model.CurrentAssistPatch(r.Assistance.Cycles)
	for _, c := range r.Assistance.Cycles {
		if c.Sequence == p.Version {
			return c, nil
		}
	}
	return model.AssistCycle{Patch: p}, nil
}
