package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
)

func (f *Runs) ClaimWorkflowCreate(ctx context.Context, id string) (bool, error) {
	fresh := false
	err := f.transact(ctx, nil, func(m *runMemory) error {
		r, ok := m.runs[id]
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		if !r.HasAdmission || runTerminal(r) {
			return runProblem(publicerr.InvalidTransition)
		}
		if r.Origin.WorkflowName != "" {
			return noRunChange{}
		}
		r.Origin.WorkflowName = nativebinding.WorkflowName(id)
		m.runs[id] = r
		fresh = true
		return nil
	})
	return fresh, err
}
