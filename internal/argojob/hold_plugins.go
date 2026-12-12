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

// Inventory only resolved locations: native argument processing precedes plugin
// selection. Invocation-dependent fields cannot safely name a frozen patch target.
func holdPluginLocations(ctx context.Context, leaf nativeLeaf) (nativeLeaf, error) {
	t := leaf.template
	inventory := &wf.Template{ArchiveLocation: t.ArchiveLocation, Inputs: wf.Inputs{Artifacts: t.Inputs.Artifacts}, Outputs: wf.Outputs{Artifacts: t.Outputs.Artifacts}}
	// Expression functions can vary between admission and execution.
	if err := checkHoldPluginFields(inventory, "{{="); err != nil {
		return leaf, err
	}
	parameters := map[string]any{}
	if leaf.workflow != nil {
		for _, p := range leaf.workflow.Spec.Arguments.Parameters {
			if p.Value != nil {
				parameters["workflow.parameters."+p.Name] = p.Value.String()
			}
		}
	}
	raw, err := json.Marshal(inventory)
	if err != nil {
		return leaf, limited()
	}
	// One native pass leaves introduced tags visible to the refusal below.
	replaced, err := argotemplate.Replace(logging.WithLogger(ctx, retryLogger{}), string(raw), parameters, true)
	if err != nil {
		return leaf, limited()
	}
	var resolved wf.Template
	if err := json.Unmarshal([]byte(replaced), &resolved); err != nil {
		return leaf, limited()
	}
	if err := checkHoldPluginFields(&resolved, "{{"); err != nil {
		return leaf, err
	}
	leaf.template = &resolved
	return leaf, nil
}

func checkHoldPluginFields(t *wf.Template, tagPrefix string) error {
	if err := holdPluginLiteral(t.ArchiveLocation, "archiveLocation", tagPrefix); err != nil {
		return err
	}
	for _, group := range []struct {
		name      string
		artifacts wf.Artifacts
	}{{"inputs.artifacts", t.Inputs.Artifacts}, {"outputs.artifacts", t.Outputs.Artifacts}} {
		for _, a := range group.artifacts {
			if err := holdPluginLiteral(&a.ArtifactLocation, group.name, tagPrefix); err != nil {
				return err
			}
		}
	}
	return nil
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
