package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/model"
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

func (f *Runs) RecordWorkflowCreateResult(ctx context.Context, id string, result model.WorkflowCreateResult) error {
	return f.transact(ctx, nil, func(m *runMemory) error {
		r, ok := m.runs[id]
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		if !r.HasAdmission || runTerminal(r) || r.Origin.NativeUID() != "" || r.Origin.WorkflowName == "" {
			return runProblem(publicerr.InvalidTransition)
		}
		if r.Origin.WorkflowCreateResult == result {
			return noRunChange{}
		}
		if r.Origin.WorkflowCreateResult != (model.WorkflowCreateResult{}) {
			return runProblem(publicerr.InvalidTransition)
		}
		r.Origin.WorkflowCreateResult = result
		m.runs[id] = r
		return nil
	})
}
