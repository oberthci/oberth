package argoworkflow

import "github.com/oberthci/oberth/internal/admissioncontract"

// The initial local scope holds the defaults merge before delivery transforms.
func (g *graph) inspectTemplates(hooks admissioncontract.PrepareHooks) {
	if !g.offline() || !g.offlineValidation || hooks.InspectTemplate == nil {
		return
	}
	for _, n := range g.scopes[""].nodes {
		hooks.InspectTemplate(*n.template.DeepCopy())
	}
}
