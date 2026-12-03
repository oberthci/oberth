package argoworkflow

import (
	"encoding/json"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

// Match sameLiveSpec's supported substitutions. Argo persists substitutions
// outside spec.templates; unsupported ones must not create unusable holds.
func (g *graph) unsupportedHoldGlobals() bool {
	spec := g.workflow.Spec
	spec.Templates = nil
	raw, err := json.Marshal(spec)
	if err != nil {
		return true
	}
	allowed := map[string]bool{}
	for _, p := range spec.Arguments.Parameters {
		if p.Value != nil {
			allowed["{{workflow.parameters."+p.Name+"}}"] = true
		}
	}
	for _, p := range g.stampedParameters(g.request) {
		if p.present {
			allowed["{{workflow.parameters."+p.name+"}}"] = true
		}
	}
	if g.policy.Release {
		for name := range (admissioncontract.ReleaseFacts{}).Parameters() {
			allowed["{{workflow.parameters."+name+"}}"] = true
		}
	}
	unsupported := false
	walkStrings(raw, func(_, value string) string {
		for _, tag := range holdTemplateTag.FindAllString(value, -1) {
			unsupported = unsupported || !allowed[tag]
		}
		return value
	})
	return unsupported
}

func holdSourceOutputsUnresolved(t *wf.Template) bool {
	for _, a := range t.Inputs.Artifacts {
		if a.Path != "/work/src" {
			continue
		}
		if t.Container != nil {
			return HoldOutputExcludes(t, t.Container) == "unresolved"
		}
		if t.Script != nil {
			return HoldOutputExcludes(t, &t.Script.Container) == "unresolved"
		}
	}
	return false
}
