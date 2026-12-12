package argojob

import (
	"context"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/common"
	"github.com/oberthci/oberth/internal/publicerr"
)

// Inventory only resolved locations: native argument processing precedes plugin
// selection. Invocation-dependent fields cannot safely name a frozen patch target.
func holdPluginLocations(ctx context.Context, leaf nativeLeaf) (nativeLeaf, error) {
	t := leaf.template
	inventory := &wf.Template{ArchiveLocation: t.ArchiveLocation, Inputs: wf.Inputs{Artifacts: t.Inputs.Artifacts}, Outputs: wf.Outputs{Artifacts: t.Outputs.Artifacts}}
	parameters := common.Parameters{}
	if leaf.workflow != nil {
		for _, p := range leaf.workflow.Spec.Arguments.Parameters {
			if p.Value != nil {
				parameters["workflow.parameters."+p.Name] = p.Value.String()
			}
		}
	}
	resolved, err := common.SubstituteParams(logging.WithLogger(ctx, retryLogger{}), inventory, parameters, nil)
	if err != nil {
		return leaf, limited()
	}
	if err := holdPluginLiteral(resolved.ArchiveLocation, "archiveLocation"); err != nil {
		return leaf, err
	}
	for _, group := range []struct {
		name      string
		artifacts wf.Artifacts
	}{{"inputs.artifacts", resolved.Inputs.Artifacts}, {"outputs.artifacts", resolved.Outputs.Artifacts}} {
		for _, a := range group.artifacts {
			if err := holdPluginLiteral(&a.ArtifactLocation, group.name); err != nil {
				return leaf, err
			}
		}
	}
	leaf.template = resolved
	return leaf, nil
}

func holdPluginLiteral(location *wf.ArtifactLocation, field string) error {
	if location == nil || location.Plugin == nil {
		return nil
	}
	p := location.Plugin
	for _, part := range []struct{ name, value string }{{"name", string(p.Name)}, {"configuration", p.Configuration}, {"key", p.Key}} {
		if strings.Contains(part.value, "{{") {
			return publicerr.New(publicerr.InvalidInput, "Unresolved plugin "+part.name+".", "Use a literal "+field+".plugin."+part.name+" for hold.", nil)
		}
	}
	return nil
}
