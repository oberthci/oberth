package argoworkflow

import (
	"strconv"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
)

func (g *graph) repairTimeWarning(hooks admissioncontract.PrepareHooks) {
	run := g.workflow.Spec.ActiveDeadlineSeconds
	if run == nil || *run <= 0 || hooks.HoldTTL <= 0 || hooks.HoldNoticeTTL <= 0 || g.policy.Release {
		return
	}
	longest := g.longestStepDeadline()
	// Subtraction avoids overflowing an authored deadline near the int64 limit.
	windows := int64(hooks.HoldTTL/time.Second) + int64(hooks.HoldNoticeTTL/time.Second)
	if longest > 0 && (*run <= longest || *run-longest < windows) {
		g.findings = append(g.findings, admissioncontract.Finding{
			Advisory: true, Code: "repair_time", Path: "spec.activeDeadlineSeconds",
			Reason: "Run deadline limits repair time",
			Remedy: "Extend the run deadline for step + notice + assist; allow for late starts.",
		})
	}
}

func (g *graph) longestStepDeadline() int64 {
	var longest int64
	for _, entry := range g.holdPlan.Entries {
		n := g.byKey[entry.Template]
		if n == nil || n.template.ActiveDeadlineSeconds == nil {
			continue
		}
		seconds, err := strconv.ParseInt(n.template.ActiveDeadlineSeconds.String(), 10, 64)
		if err == nil && seconds > longest {
			longest = seconds
		}
	}
	return longest
}
