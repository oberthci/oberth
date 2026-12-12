package argojob

import (
	"context"
	"encoding/json"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	argotemplate "github.com/argoproj/argo-workflows/v4/util/template"
	"github.com/oberthci/oberth/internal/publicerr"
)

// Inventory only resolved plugin fields: native argument processing precedes
// selection. Invocation-dependent fields cannot safely name a frozen patch target.
func holdPluginLocations(ctx context.Context, leaf nativeLeaf) (nativeLeaf, error) {
	t := leaf.template
	inventory := (&wf.Template{ArchiveLocation: t.ArchiveLocation, Inputs: wf.Inputs{Artifacts: t.Inputs.Artifacts}, Outputs: wf.Outputs{Artifacts: t.Outputs.Artifacts}}).DeepCopy()
	parameters := map[string]any{}
	if leaf.workflow != nil {
		for _, p := range leaf.workflow.Spec.Arguments.Parameters {
			if p.Value != nil {
				parameters["workflow.parameters."+p.Name] = p.Value.String()
			}
		}
	}
	if err := resolveHoldPluginLocation(ctx, inventory.ArchiveLocation, "archiveLocation", parameters); err != nil {
		return leaf, err
	}
	for _, group := range []struct {
		name      string
		artifacts wf.Artifacts
	}{{"inputs.artifacts", inventory.Inputs.Artifacts}, {"outputs.artifacts", inventory.Outputs.Artifacts}} {
		for i := range group.artifacts {
			if err := resolveHoldPluginLocation(ctx, &group.artifacts[i].ArtifactLocation, group.name, parameters); err != nil {
				return leaf, err
			}
		}
	}
	leaf.template = inventory
	return leaf, nil
}

func resolveHoldPluginLocation(ctx context.Context, location *wf.ArtifactLocation, field string, parameters map[string]any) error {
	if location == nil || location.Plugin == nil {
		return nil
	}
	// Expression functions can vary between admission and execution.
	if err := holdPluginLiteral(location, field, "{{="); err != nil {
		return err
	}
	raw, err := json.Marshal(location.Plugin)
	if err != nil {
		return limited()
	}
	// One native pass leaves introduced tags visible to the refusal below.
	replaced, err := argotemplate.Replace(logging.WithLogger(ctx, retryLogger{}), string(raw), parameters, true)
	if err != nil {
		return limited()
	}
	var resolved wf.PluginArtifact
	if err := json.Unmarshal([]byte(replaced), &resolved); err != nil {
		return limited()
	}
	location.Plugin = &resolved
	return holdPluginLiteral(location, field, "{{")
}

func holdPluginLiteral(location *wf.ArtifactLocation, field, tagPrefix string) error {
	if location == nil || location.Plugin == nil {
		return nil
	}
	p := location.Plugin
	for _, part := range []struct{ name, value string }{{"name", string(p.Name)}, {"configuration", p.Configuration}, {"key", p.Key}} {
		if strings.Contains(part.value, tagPrefix) {
			return publicerr.New(publicerr.InvalidInput, "Unresolved plugin "+part.name+".", "Use a literal "+field+".plugin."+part.name+" for hold.", nil)
		}
	}
	return nil
}
