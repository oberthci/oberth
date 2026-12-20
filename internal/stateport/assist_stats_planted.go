package stateport

import (
	"slices"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// The audit mark is scoped to an exact generation. A different failure on the
// same run, including a later hold of the same step, remains in the cohort.
func (f AssistStatsRun) withoutPlantedHolds() (AssistStatsRun, int) {
	keys := map[statsCycleKey]bool{}
	paths := map[string]bool{}
	for _, a := range f.Audits {
		if a.Planted && a.Cycle != nil {
			keys[a.key()], paths[a.Step] = true, true
		}
	}
	if len(keys) == 0 {
		return f, 0
	}
	f.Cycles = slices.DeleteFunc(slices.Clone(f.Cycles), func(c model.AssistCycle) bool {
		return keys[statsKey(c)]
	})
	f.Audits = slices.DeleteFunc(slices.Clone(f.Audits), func(a AssistStatsAudit) bool {
		return a.Cycle != nil && keys[a.key()]
	})
	f.HoldEnds = slices.DeleteFunc(slices.Clone(f.HoldEnds), func(end model.HoldEnd) bool {
		return keys[statsCycleKey{end.NodeID, end.PodUID, f.Run.Origin.NativeUID(), end.Generation}]
	})
	// A marked authored path is not a second, unrecorded failure. A real hold
	// on that path is counted from its own evidence below.
	f.Nodes = slices.DeleteFunc(slices.Clone(f.Nodes), func(n Node) bool { return paths[n.Path] })
	f.Run.Steps = slices.DeleteFunc(slices.Clone(f.Run.Steps), func(s stepmodel.RunStep) bool { return paths[s.Path] })
	if f.Run.Failure != nil && paths[f.Run.Failure.Step] {
		f.Run.Failure = nil
	}
	return f, len(keys)
}
