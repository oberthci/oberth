package argoworkflow

import (
	"context"
	"fmt"
	"math"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func (g *graph) cpuWarnings(history func(context.Context, []string) map[string]float64) {
	if history == nil {
		return
	}
	plan := g.plan()
	names := make([]string, 0, len(plan.Entries))
	for _, entry := range plan.Entries {
		names = append(names, entry.Name)
	}
	typical := history(g.ctx, names)
	for _, entry := range plan.Entries {
		n := g.byKey[entry.Template]
		if n == nil {
			continue
		}
		use, known := typical[entry.Name]
		if !known || use < 0 || math.IsNaN(use) || math.IsInf(use, 0) {
			continue
		}
		cores := commandCPURequest(n)
		if cores <= .25 || cores <= 2*use {
			continue
		}
		path := entry.Path
		if path == "" {
			path = entry.Name
		}
		g.findings = append(g.findings, admissioncontract.Finding{
			Advisory: true, Code: "cpu_request", Path: path,
			Reason: "CPU request exceeds typical use",
			Remedy: fmt.Sprintf("CPU request %.0fm; typical use %.0fm. %s", cores*1000, use*1000, stepmodel.ResourceRequestAdvice(true, false)),
		})
	}
}

func commandCPURequest(n *node) float64 {
	main := n.template.Container
	if main == nil && n.template.Script != nil {
		main = &n.template.Script.Container
	}
	if main == nil {
		return 0
	}
	request := main.Resources.Requests[core.ResourceCPU]
	return request.AsApproximateFloat64()
}
