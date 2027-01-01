package argoworkflow

import (
	"errors"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
)

func TestNativeCallerBlame(t *testing.T) {
	for _, tc := range []struct{ name, path string }{
		{"missing", `spec.templates["main"].steps[1]["demo-vs"]`},
		{"when", `spec.templates["main"].dag.tasks[demo-vs]`},
		{"argument", `spec.templates["main"].dag.tasks[demo-vs]`},
		{"duplicate", `spec.templates["leaf"]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := planDAG()
			param := wf.Parameter{Name: "plan"}
			w.Spec.Templates[1].Inputs.Parameters = []wf.Parameter{param}
			args := wf.Arguments{Parameters: []wf.Parameter{{Name: "plan", Value: wf.AnyStringPtr("ok")}}}
			main := &w.Spec.Templates[0]
			if tc.name == "missing" {
				main.DAG = nil
				main.Steps = []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "demo-ct", Template: "leaf", Arguments: args}}}, {Steps: []wf.WorkflowStep{{Name: "demo-vs", Template: "leaf"}}}}
			} else {
				main.DAG.Tasks = []wf.DAGTask{{Name: "demo-ct", Template: "leaf", Arguments: args}, {Name: "demo-vs", Template: "leaf", Arguments: *args.DeepCopy()}}
				switch tc.name {
				case "when":
					main.DAG.Tasks[1].When = "{{workflow.parameters.missing}} == true"
				case "argument":
					main.DAG.Tasks[1].Arguments.Parameters[0].Value = wf.AnyStringPtr("{{workflow.parameters.missing}}")
				case "duplicate":
					w.Spec.Templates[1].Inputs.Parameters = append(w.Spec.Templates[1].Inputs.Parameters, param)
				}
			}
			_, err := Prepare(t.Context(), requestFor(t, w), Policy{}, identityHooks())
			var refused *AdmissionError
			if !errors.As(err, &refused) || len(refused.Findings) == 0 {
				t.Fatal(err)
			}
			if refused.Findings[0].Path != tc.path {
				t.Errorf("wrong target %s", refused.Findings[0].Path)
			}
			if tc.name != "duplicate" && strings.Contains(refused.Detail, "demo-ct") {
				t.Error("an unrelated caller was blamed")
			}
		})
	}
}
