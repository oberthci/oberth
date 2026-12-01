package stateport

import (
	"cmp"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
)

// ArmedStepMayHaveHeld excludes an armed run unless every executed native node
// has proven physical Pod continuity. Never-run skips need no Pod. Missing
// evidence, replacements and recorded restarts fail closed across the whole run;
// only the final attempt still decides the armed step's native verdict.
func ArmedStepMayHaveHeld(plan admissioncontract.Plan, nodes []Node) bool {
	if !slices.ContainsFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.HoldArmed }) {
		return false
	}
	latest := map[string]Node{}
	for _, n := range nodes {
		if unprovenPod(n) {
			return true
		}
		old, ok := latest[n.Path]
		if !ok || nativeAttemptCompare(old, n) < 0 {
			latest[n.Path] = n
		}
	}
	for _, entry := range plan.Entries {
		found := false
		leaf := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{entry}}
		for path, n := range latest {
			if !NativePlanPath(leaf, path) {
				continue
			}
			found = true
			if entry.HoldArmed && !ordinaryArmedAttempt(n) {
				return true
			}
		}
		if !found {
			return true
		}
	}
	return false
}

func unprovenPod(n Node) bool {
	return n.PodReplaced || n.PodRestarted || !neverRan(n) && (!n.PodContinuity || n.PodUID == "")
}

func ordinaryArmedAttempt(n Node) bool {
	if n.PodRestarted {
		return false
	}
	if n.Status == stepmodel.StepPassed {
		return true
	}
	return neverRan(n)
}

func neverRan(n Node) bool {
	return n.Status == stepmodel.StepSkipped && n.NeverRunSkip && n.PodName == "" && n.PodUID == "" && n.Exit == nil
}

func nativeAttemptCompare(a, b Node) int {
	if len(a.Order) > 0 && len(b.Order) > 0 {
		if c := slices.Compare(a.Order, b.Order); c != 0 {
			return c
		}
	}
	if a.StartedAt != nil && b.StartedAt != nil && !a.StartedAt.Equal(*b.StartedAt) {
		if a.StartedAt.Before(*b.StartedAt) {
			return -1
		}
		return 1
	}
	return cmp.Or(cmp.Compare(a.Attempt, b.Attempt), cmp.Compare(a.NodeID, b.NodeID))
}
