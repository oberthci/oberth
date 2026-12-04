package argoworkflow

import "github.com/oberthci/oberth/internal/sourcecontract"

// Every main checkout contains the whole source tree. No narrower file scope or
// side-effect-free replay guarantee is inferred from a step's name or command.
func (g *graph) planSourceScope(n *node) string {
	if g == nil || g.inventory == nil {
		return ""
	}
	for _, a := range n.template.Inputs.Artifacts {
		for d := range g.inventory.all[slot{n, a.Name}] {
			if d.Kind == sourcecontract.Main {
				return "main"
			}
		}
	}
	return "none"
}
