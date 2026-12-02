package stateport

import (
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
)

// ArmedStepMayHaveHeld excludes an armed run unless every executed native node
// has proven physical Pod continuity. Never-run skips need no Pod. Missing
// evidence, replacements and recorded restarts fail closed across the whole run.
// Every armed attempt must have passed or positively skipped without running.
func ArmedStepMayHaveHeld(plan admissioncontract.Plan, nodes []Node) bool {
	if !slices.ContainsFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.HoldArmed }) {
		return false
	}
	for _, n := range nodes {
		if unprovenPod(n) {
			return true
		}
	}
	for _, entry := range plan.Entries {
		found := false
		leaf := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{entry}}
		for _, n := range nodes {
			if !NativePlanPath(leaf, n.Path) {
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
