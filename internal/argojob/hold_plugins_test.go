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
			t.Run(scope+"/"+field, func(t *testing.T) {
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
			})
		}
	}
}
