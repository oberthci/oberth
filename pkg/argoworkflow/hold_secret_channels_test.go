package argoworkflow

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func TestHoldSecretParametersFromCredentialRoutes(t *testing.T) {
	for _, route := range []string{"env", "envFrom", "init env", "sidecar env", "workflow volume", "declared secret", "identity"} {
		t.Run(route, func(t *testing.T) {
			w := artifactProducerWorkflow(route, false)
			producer, consumer := &w.Spec.Templates[0], &w.Spec.Templates[1]
			producer.Outputs.Parameters = []wf.Parameter{{Name: "data", ValueFrom: &wf.ValueFrom{Path: "/tmp/data"}}}
			consumer.Inputs.Artifacts = consumer.Inputs.Artifacts[:1]
			consumer.Inputs.Parameters = []wf.Parameter{{Name: "data"}}
			consumer.Container.Args = []string{"{{inputs.parameters.data}}"}
			w.Spec.Templates[2].DAG.Tasks[1].Arguments = wf.Arguments{Parameters: []wf.Parameter{{Name: "data", Value: wf.AnyStringPtr("{{tasks.produce.outputs.parameters.data}}")}}}
			checkArtifactProducerTaint(t, w)
		})
	}
}

func TestHoldParameterExpressionOrigins(t *testing.T) {
	for _, tc := range []struct {
		value string
		safe  bool
	}{
		{"'tasks.produce.outputs.parameters.data'", true},
		{"sprig.upper('workflow.outputs.parameters.data')", true},
		{"tasks['produce'].outputs.parameters.data", false},
		{"$env['tasks']['produce']['outputs']['parameters']['data']", false},
		{"inputs.parameters.data", false},
		{"workflow.outputs.parameters.data", false},
		{"inputs[", false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			w := simpleWorkflow()
			w.Spec.Templates[0].Container.Args = []string{"{{=" + tc.value + "}}"}
			entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
			if entry.HoldEligible != tc.safe {
				t.Fatal("expression origin classified incorrectly", entry)
			}
		})
	}
}

func TestHoldUnlinkedArtifactReasonStaysShort(t *testing.T) {
	w := simpleWorkflow()
	w.Spec.Templates[0].Inputs.Artifacts = []wf.Artifact{{Name: strings.Repeat("x", 100), Path: "/inputs/data", ArtifactLocation: wf.ArtifactLocation{S3: &wf.S3Artifact{Key: "data"}}}}
	entry := holdPlanFor(t, w, requestFor(t, w), Policy{}).Entries[0]
	if entry.HoldEligible || entry.HoldRefusal != "input origin unknown" || len(entry.HoldRefusal) > 40 {
		t.Fatal("untrusted artifact name inflated the typed refusal", entry)
	}
}

func TestHoldUnlinkedArtifactOrigins(t *testing.T) {
	for _, from := range []string{"", "{{tasks.produce.outputs.artifacts.missing}}", "{{inputs.artifacts.missing}}", "{{workflow.outputs.artifacts.data}}"} {
		t.Run(from, func(t *testing.T) {
			w := artifactProducerWorkflow("env", false)
			argument := &w.Spec.Templates[2].DAG.Tasks[1].Arguments.Artifacts[0]
			argument.From = from
			w.Spec.ArtifactRepositoryRef = &wf.ArtifactRepositoryRef{ConfigMap: "artifacts", Key: "default"}
			plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
			if plan.Entries[1].HoldEligible || plan.Entries[1].HoldRefusal != "input data: origin unknown" {
				t.Fatal("unresolved producer link escaped eligibility", plan)
			}
		})
	}
}

func TestHoldDynamicGlobalParameterOrigin(t *testing.T) {
	w := artifactProducerWorkflow("env", false)
	producer, consumer := &w.Spec.Templates[0], &w.Spec.Templates[1]
	producer.Inputs.Parameters = []wf.Parameter{{Name: "name", Value: wf.AnyStringPtr("shared")}}
	producer.Outputs.Parameters = []wf.Parameter{{Name: "data", GlobalName: "{{inputs.parameters.name}}", ValueFrom: &wf.ValueFrom{Path: "/tmp/data"}}}
	consumer.Inputs.Artifacts = consumer.Inputs.Artifacts[:1]
	consumer.Container.Args = []string{"{{workflow.outputs.parameters.shared}}"}
	// A second, public export must not hide a potentially aliasing dynamic name.
	public := sourceWorkflow().Spec.Templates[0]
	public.Name = "public"
	public.Outputs.Parameters = []wf.Parameter{{Name: "data", GlobalName: "shared", Value: wf.AnyStringPtr("public")}}
	w.Spec.Templates = append(w.Spec.Templates, public)
	plan := holdPlanFor(t, w, requestFor(t, w), Policy{})
	if plan.Entries[1].HoldEligible || plan.Entries[1].HoldRefusal != "input origin unknown" {
		t.Fatal("dynamic global export hid a secret origin", plan)
	}
}
