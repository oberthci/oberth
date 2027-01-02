package argoworkflow

import (
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

func fileParameter(n *node, name string) *wf.Parameter {
	if name == "" || len(name) > 128 {
		return nil
	}
	for i := range n.template.Outputs.Parameters {
		p := &n.template.Outputs.Parameters[i]
		if p.Name == name && p.ValueFrom != nil && p.ValueFrom.Path != "" {
			return p
		}
	}
	return nil
}

// A sibling can pass credentials through a shared volume. The server cannot
// read back delivered secrets, so decide once for the whole authored workflow.
func (g *graph) reportScope() error {
	for _, n := range g.nodes {
		if n.template.Metadata.Annotations[reportAnnotation] == "" {
			continue
		}
		if slices.ContainsFunc(g.nodes, g.holdSecretIntent) || slices.ContainsFunc(g.nodes, g.holdInputSecret) {
			return refusal(n.path+".metadata.annotations["+reportAnnotation+"]", "report_secret")
		}
		break
	}
	return nil
}

func (g *graph) outputLocation(n *node, a wf.Artifact) {
	if a.HasLocation() || a.From != "" || a.FromExpression != "" {
		return
	}
	if loc := n.template.ArchiveLocation; loc != nil && loc.HasLocation() {
		return
	}
	g.findings = append(g.findings, admissioncontract.Finding{
		Advisory: true, Path: n.path + ".outputs.artifacts[" + a.Name + "]", Code: "artifact_location",
		Reason: "output artifact has no location",
		Remedy: "Set an artifact destination or declare a file output parameter. Oberth supplies no artifact repository.",
	})
}
