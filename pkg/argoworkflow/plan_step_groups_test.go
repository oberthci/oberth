package argoworkflow

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
)

func TestStepsGroupingUsesStructuredIndex(t *testing.T) {
	w := planDAG()
	w.Spec.Templates[0].DAG = nil
	w.Spec.Templates[0].Steps = []wf.ParallelSteps{
		{Steps: []wf.WorkflowStep{{Name: "a", Template: "leaf"}, {Name: "b", Template: "leaf"}}},
		{Steps: []wf.WorkflowStep{{Name: "c", Template: "leaf"}, {Name: "d", Template: "leaf"}}},
	}
	g := newGraph(t.Context(), w, admissioncontract.PrepareRequest{}, Policy{})
	g.build()
	calls := g.nodes[0].calls
	for _, c := range calls {
		c.suffix = "unrelated-presentation"
	}
	plan := g.plan()
	if len(plan.Entries) != 4 {
		t.Fatal(plan)
	}
	a, b, c, d := plan.Entries[0], plan.Entries[1], plan.Entries[2], plan.Entries[3]
	if a.ParallelGroup == 0 || a.ParallelGroup != b.ParallelGroup || c.ParallelGroup == 0 || c.ParallelGroup != d.ParallelGroup || a.ParallelGroup == c.ParallelGroup {
		t.Fatal("formatted paths decide grouping", plan)
	}
}
