package argojob

import (
	"errors"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldPluginUnresolvedFields(t *testing.T) {
	for _, scope := range []string{"archiveLocation", "inputs.artifacts", "outputs.artifacts"} {
		for _, field := range []string{"name", "configuration", "key"} {
			t.Run(scope+"/"+field, func(t *testing.T) { checkHoldPluginUnresolvedField(t, scope, field) })
		}
	}
}

func checkHoldPluginUnresolvedField(t *testing.T, scope, field string) {
	t.Helper()
	plugin := &wf.PluginArtifact{Name: "oberth", Configuration: "{}", Key: "result"}
	value := "{{inputs.parameters.private-value}}"
	switch field {
	case "name":
		plugin.Name = wf.ArtifactPluginName(value)
	case "configuration":
		plugin.Configuration = value
	case "key":
		plugin.Key = value
	}
	location := wf.ArtifactLocation{Plugin: plugin}
	template := &wf.Template{}
	switch scope {
	case "archiveLocation":
		template.ArchiveLocation = &location
	case "inputs.artifacts":
		template.Inputs.Artifacts = []wf.Artifact{{ArtifactLocation: location}}
	case "outputs.artifacts":
		template.Outputs.Artifacts = []wf.Artifact{{ArtifactLocation: location}}
	}
	_, err := holdPluginLocations(t.Context(), nativeLeaf{template: template})
	var refusal *publicerr.Error
	if !errors.As(err, &refusal) || refusal.Reason() != "Unresolved plugin "+field+"." || !strings.Contains(refusal.Remedy(), scope+".plugin."+field) || strings.Contains(err.Error(), "private-value") {
		t.Fatalf("unresolved plugin field needs a bounded refusal without its value: %v", err)
	}
}

func TestHoldPluginExpressionValuesRefuse(t *testing.T) {
	for _, value := range []string{"{{=sprig.toString(1)}}", "{{workflow.parameters.indirect}}", "{{workflow.parameters.left}}{{workflow.parameters.right}}"} {
		t.Run(value, func(t *testing.T) {
			w := &wf.Workflow{Spec: wf.WorkflowSpec{Arguments: wf.Arguments{Parameters: []wf.Parameter{{Name: "indirect", Value: wf.AnyStringPtr("{{=sprig.toString(1)}}")}, {Name: "left", Value: wf.AnyStringPtr("{")}, {Name: "right", Value: wf.AnyStringPtr("{=sprig.toString(1)}}")}}}}}
			leaf := &wf.Template{ArchiveLocation: &wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Key: "result", Configuration: value}}}
			_, err := holdPluginLocations(t.Context(), nativeLeaf{workflow: w, template: leaf})
			var refusal *publicerr.Error
			if !errors.As(err, &refusal) || refusal.Reason() != "Unresolved plugin configuration." || !strings.Contains(refusal.Remedy(), "archiveLocation.plugin.configuration") {
				t.Fatalf("plugin expressions must refuse before evaluation: %v", err)
			}
		})
	}
}

func TestHoldPluginInventoryOnlyResolvesPluginFields(t *testing.T) {
	w := &wf.Workflow{Spec: wf.WorkflowSpec{Arguments: wf.Arguments{Parameters: []wf.Parameter{{Name: "configuration", Value: wf.AnyStringPtr("{}")}}}}}
	leaf := &wf.Template{ArchiveLocation: &wf.ArtifactLocation{Plugin: &wf.PluginArtifact{Name: "oberth", Key: "result", Configuration: "{{workflow.parameters.configuration}}"}}, Outputs: wf.Outputs{Artifacts: []wf.Artifact{{Name: "result", ArtifactLocation: wf.ArtifactLocation{Raw: &wf.RawArtifact{Data: "{{=sprig.toString(1)}}"}}}}}}
	resolved, err := holdPluginLocations(t.Context(), nativeLeaf{workflow: w, template: leaf})
	if err != nil {
		t.Fatal(err)
	}
	if resolved.template.Outputs.Artifacts[0].Raw.Data != leaf.Outputs.Artifacts[0].Raw.Data {
		t.Fatal("plugin inventory evaluated an unrelated artifact payload")
	}
	if resolved.template.ArchiveLocation.Plugin.Configuration != "{}" || leaf.ArchiveLocation.Plugin.Configuration != "{{workflow.parameters.configuration}}" {
		t.Fatal("plugin inventory lost detached native substitution")
	}
}
