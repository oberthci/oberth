package argojob_test

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"testing"
)

func TestReviewUnreachableInputCall(t *testing.T) {
	for _, unused := range []bool{false, true} {
		t.Run(map[bool]string{false: "reachable-only", true: "with-unused-template"}[unused], func(t *testing.T) {
			w, _ := forwardedHoldWorkflow("dag", true)
			if unused {
				w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "unused", Inputs: wf.Inputs{Artifacts: []wf.Artifact{{Name: "data"}}}, DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "unused-call", Template: "build", Arguments: wf.Arguments{Artifacts: []wf.Artifact{{Name: "data", From: "{{inputs.artifacts.data}}"}}}}}}})
			}
			p, err := tryPreparePodEvidenceWorkflow(t, "explicit", w)
			if err != nil {
				t.Fatal("unreachable call changed reachable admission", err)
			}
			if !p.View().Plan.Entries[0].HoldArmed {
				t.Fatal("reachable leaf lost arming", p.View().Plan)
			}
		})
	}
}
