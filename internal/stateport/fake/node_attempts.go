package fake

import (
	"context"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func (f *Runs) OpenNodeAttempts(ctx context.Context, id string, cycle int64, attempts map[string]int) error {
	return f.transact(ctx, nil, func(m *runMemory) error {
		r, ok := m.runs[id]
		if !ok {
			return runProblem(publicerr.NotFound)
		}
		if !acceptedNodeRestart(r, cycle) {
			return runProblem(publicerr.Conflict)
		}
		e := m.native[id]
		change, valid := stateport.OpenNodeAttemptSet(cloneNodes(e.Stored), cycle, attempts)
		if !valid {
			return runProblem(publicerr.Conflict)
		}
		if len(change.Changed) == 0 {
			return nil
		}
		e.Stored, e.Sequence, e.Nodes, e.Expected = change.Nodes, e.Sequence+1, nil, 0
		m.native[id] = e
		r.EvidenceComplete = false
		r.Steps = stateport.RestartedSteps(r, r.Steps, change.Nodes, cycle)
		m.runs[id] = r
		return nil
	})
}

func acceptedNodeRestart(r stateport.Run, cycle int64) bool {
	if cycle < 1 || runTerminal(r) || !r.Origin.HasAssistance() {
		return false
	}
	for _, c := range r.Assistance.Cycles {
		if c.Sequence == cycle && c.Actor != "" && c.NativeUID == r.Origin.NativeUID() {
			return true
		}
	}
	return false
}
