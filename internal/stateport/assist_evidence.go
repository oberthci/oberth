package stateport

import (
	"cmp"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
)

// ArmedStepExclusion excludes an armed run unless every executed native node
// has proven physical Pod continuity. Never-run skips need no Pod. Missing
// evidence, replacements and recorded restarts fail closed across the whole run.
// Armed attempts must pass, skip without running, or fail before the hold gate.
func ArmedStepExclusion(plan admissioncontract.Plan, nodes []Node) model.AssistanceExclusion {
	if !slices.ContainsFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.HoldArmed }) {
		return model.AssistanceExclusion{}
	}
	nodes = slices.Clone(nodes)
	slices.SortFunc(nodes, func(a, b Node) int { return cmp.Or(cmp.Compare(a.Path, b.Path), nativeAttemptCompare(a, b)) })
	for _, n := range nodes {
		if unprovenPod(n) {
			reason := model.AssistanceHoldUnknown
			if n.PodReplaced || n.PodRestarted {
				reason = model.AssistancePodReplaced
			}
			return model.AssistanceExclusion{Reason: reason, Step: n.Path}
		}
	}
	return armedPlanExclusion(plan, nodes)
}

func armedPlanExclusion(plan admissioncontract.Plan, nodes []Node) model.AssistanceExclusion {
	for _, entry := range plan.Entries {
		found := false
		leaf := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{entry}}
		for _, n := range nodes {
			if !NativePlanPath(leaf, n.Path) {
				continue
			}
			found = true
			if entry.HoldArmed && !ordinaryArmedAttempt(n) {
				return model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: n.Path}
			}
		}
		if !found {
			return model.AssistanceExclusion{Reason: model.AssistanceHoldUnknown, Step: entry.Path}
		}
	}
	return model.AssistanceExclusion{}
}

func unprovenPod(n Node) bool {
	return n.PodReplaced || n.PodRestarted || !neverRan(n) && (!n.PodContinuity || n.PodUID == "")
}

func ordinaryArmedAttempt(n Node) bool {
	if n.PodRestarted {
		return false
	}
	if n.Status == stepmodel.StepPassed || n.Status == stepmodel.StepFailed && n.BeforeFinalHoldAttempt {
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
