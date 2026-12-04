package argoworkflow

import (
	"context"
	"encoding/json"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/sourcecontract"
)

func TestPlanSourceScopeSurvivesSeal(t *testing.T) {
	for _, kind := range []string{"main", "pin", "none", "forwarded"} {
		t.Run(kind, func(t *testing.T) {
			w := sourceWorkflow()
			want := "main"
			switch kind {
			case "pin":
				w.Spec.Templates[0].Inputs.Artifacts = []wf.Artifact{pinInput(t, "source")}
				w.Spec.Templates[0].Container.WorkingDir = "/work/sources/source"
				want = "none"
			case "none":
				w = simpleWorkflow()
				want = "none"
			case "forwarded":
				leaf := w.Spec.Templates[0]
				leaf.Name, leaf.Inputs.Artifacts[0].Plugin = "leaf", nil
				source := mainSource()
				source.Path, source.Mode = "", nil
				w.Spec.Templates = []wf.Template{{Name: "main", Inputs: wf.Inputs{Artifacts: []wf.Artifact{source}}, DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "renamed", Template: "leaf", Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "source", From: "{{inputs.artifacts.source}}"}}}}}}}, leaf}
			}
			r := requestFor(t, w)
			hooks := identityHooks()
			hooks.BindSource = func(_ context.Context, d sourcecontract.Descriptor) (sourcecontract.Binding, error) {
				return boundEvidence(r, d), nil
			}
			prepared, err := Prepare(t.Context(), r, Policy{}, hooks)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := json.Marshal(prepared.View().Plan)
			if err != nil {
				t.Fatal(err)
			}
			var plan admissioncontract.Plan
			if err = json.Unmarshal(raw, &plan); err != nil {
				t.Fatal(err)
			}
			if len(plan.Entries) != 1 || plan.Entries[0].SourceScope != want || plan.Entries[0].Template != "" {
				t.Fatalf("persisted plan: %s; want source scope %s", raw, want)
			}
		})
	}
}
