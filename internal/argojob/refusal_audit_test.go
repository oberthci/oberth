package argojob_test

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMissingPriorityOwnsFailureAndHoldBucket(t *testing.T) {
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowFailed
	n := nativeNode("one", ".build", wf.NodeError, 1)
	n.Message = `pods "step" is forbidden: no PriorityClass with name fast was found`
	w.Status.Nodes[n.ID] = n
	out := project(t, argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
	if out.Failure == nil || out.Failure.Class != stepmodel.FailureInfrastructure || out.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatalf("deterministic reference offers a rerun: %+v", out.Failure)
	}
	r := stateport.Run{}
	r.Steps = out.Steps
	r.Origin.AssistRequested = true
	var stats stateport.AssistStatsAccumulator
	if _, err := stats.Add(t.Context(), []stateport.AssistStatsRun{{Run: r}}); err != nil {
		t.Fatal(err)
	}
	got, _ := stats.Result()
	if len(got.UnrecordedHoldReasons) != 1 || got.UnrecordedHoldReasons[0].Reason != "before hold: PriorityClass not found" {
		t.Fatalf("missing reference became a hold recording gap: %+v", got)
	}
}

func TestPodAdmissionRefusalNeedsRepairBeforeRerun(t *testing.T) {
	w := nativeWorkflow()
	w.Status.Phase = wf.WorkflowFailed
	n := nativeNode("one", ".build", wf.NodeError, 1)
	n.Message = `pods "step" is forbidden: error looking up service account runs/missing: serviceaccount "missing" not found`
	w.Status.Nodes[n.ID] = n
	out := project(t, argojob.Projection{Workflow: w, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}})
	if out.Failure == nil || out.Failure.Class != stepmodel.FailureInfrastructure || out.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatalf("cluster configuration offers unchanged rerun: %+v", out.Failure)
	}
}
