package argojob_test

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestMissingPriorityKeepsFailedStatusAndRequiresRepair(t *testing.T) {
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowFailed
	n := nativeNode("one", ".build", wf.NodeError, 1)
	n.Message = `pods "step" is forbidden: no PriorityClass with name fast was found`
	w.Status.Nodes[n.ID] = n
	out := project(t, argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
	if len(out.Steps) != 1 || out.Steps[0].Status != stepmodel.StepFailed || out.Failure == nil || out.Failure.Class != stepmodel.FailureInfrastructure || out.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatalf("missing reference lost failed status or requires no repair: %+v", out)
	}
}
