package argojob_test

import (
	"reflect"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func TestFailedSchedulingResourceReasonAndDetail(t *testing.T) {
	const message = "0/1 nodes are available: 1 Insufficient cpu. preemption: not eligible due to preemptionPolicy=Never."
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodePending, 1)
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 0)
	// The scheduler writes the same diagnosis to FailedScheduling and PodScheduled.
	p.Status = core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: message}}}
	p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("3020m")}
	p.Spec.PreemptionPolicy = new(core.PreemptNever)
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}
	before, workflowBefore := p.DeepCopy(), w.DeepCopy()
	for _, tc := range []struct {
		name, want string
		snapshot   argowatch.ResourceCapacity
	}{
		{"fallback", "not enough CPU on any node", argowatch.ResourceCapacity{}},
		{"cached capacity", "needs 3.0 CPU; 1.2 free", argowatch.ResourceCapacity{Free: core.ResourceList{core.ResourceCPU: resource.MustParse("1200m")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: plan, Resources: tc.snapshot})
			step := out.Steps[0]
			if step.DisplayReason != tc.want || step.Status != stepmodel.StepQueued || step.Detail != message || len(step.DisplayReason) > 40 {
				t.Fatalf("%+v", step)
			}
			if out.Reason != tc.want || step.Diagnostic.Cause != "node" || strings.Join(step.Diagnostic.Constraints, ",") != "cpu" {
				t.Fatalf("wait diagnostic lost: %+v", out)
			}
			if !reflect.DeepEqual(p, before) || !reflect.DeepEqual(w, workflowBefore) {
				t.Fatal("observation changed native scheduling inputs")
			}
		})
	}
	p.Status.Phase = core.PodRunning
	n.Phase = wf.NodeRunning
	w.Status.Nodes[n.ID] = n
	out := project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: plan})
	if stepmodel.ResourceWait(out.Steps[0].DisplayReason) {
		t.Fatal("old scheduler message survived Pod startup", out.Steps[0])
	}
}
