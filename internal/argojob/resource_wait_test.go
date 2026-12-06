package argojob_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	out := project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: plan})
	step := out.Steps[0]
	const want = "not enough CPU on any node"
	if step.DisplayReason != want || step.Status != stepmodel.StepQueued || step.Detail != message || len(step.DisplayReason) > 40 {
		t.Fatalf("%+v", step)
	}
	if out.Reason != want || step.Diagnostic.Cause != "node" || strings.Join(step.Diagnostic.Constraints, ",") != "cpu" {
		t.Fatalf("wait diagnostic lost: %+v", out)
	}
	if !reflect.DeepEqual(p, before) || !reflect.DeepEqual(w, workflowBefore) {
		t.Fatal("observation changed native scheduling inputs")
	}
	p.Status.Phase = core.PodRunning
	n.Phase = wf.NodeRunning
	w.Status.Nodes[n.ID] = n
	out = project(t, argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: plan})
	if stepmodel.ResourceWait(out.Steps[0].DisplayReason) {
		t.Fatal("old scheduler message survived Pod startup", out.Steps[0])
	}
}

func TestResourceWaitCapturesPodSpecAndOptionalCapacity(t *testing.T) {
	for _, kind := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
		t.Run(string(kind), func(t *testing.T) {
			w := nativeWorkflow()
			n := nativeNode("one", ".build", wf.NodePending, 1)
			w.Status.Nodes[n.ID] = n
			p := nativePod(w, n, 0)
			p.CreationTimestamp = meta.NewTime(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
			p.Status = core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: "0/1 nodes are available: 1 Insufficient " + string(kind) + "."}}}
			p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("3900m"), core.ResourceMemory: resource.MustParse("4Gi")}
			in := argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}
			before := p.DeepCopy()
			out := project(t, in)
			fact := out.Steps[0].Diagnostic.ResourceWait
			wantRequest, wantCapacity := int64(3900), int64(10500)
			if kind == core.ResourceMemory {
				wantRequest, wantCapacity = 4<<30, 16<<30
			}
			if !reflect.DeepEqual(fact, &stepmodel.ResourceWaitFact{Since: p.CreationTimestamp.Time, Resource: string(kind), Request: wantRequest}) {
				t.Fatalf("Pod wait facts missing: %+v", fact)
			}
			in.Allocatable = core.ResourceList{core.ResourceCPU: resource.MustParse("10.5"), core.ResourceMemory: resource.MustParse("16Gi")}
			out = project(t, in)
			if out.Diagnostic.ResourceWait.Allocatable != wantCapacity || !reflect.DeepEqual(before, p) {
				t.Fatal("capacity missing or Pod changed", out.Diagnostic.ResourceWait)
			}
			out.Diagnostic.ResourceWait.Request = 1
			if out.Steps[0].Diagnostic.ResourceWait.Request != wantRequest {
				t.Fatal("run wait aliases step wait")
			}
			p.Status.Phase, n.Phase = core.PodRunning, wf.NodeRunning
			w.Status.Nodes[n.ID] = n
			in.Previous = out.Steps
			if got := project(t, in); got.Steps[0].Diagnostic.ResourceWait != nil || got.Diagnostic.ResourceWait != nil {
				t.Fatal("old wait survived Pod startup", got)
			}
		})
	}
}

func TestResourceWaitUsesEffectiveSchedulingRequest(t *testing.T) {
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodePending, 1)
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 0)
	p.CreationTimestamp = meta.NewTime(time.Unix(1, 0))
	p.Status = core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: "0/1 nodes are available: 1 Insufficient cpu."}}}
	p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("3900m")}
	p.Spec.Containers = append(p.Spec.Containers, core.Container{Name: "sidecar", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("100m")}}})
	p.Spec.InitContainers = []core.Container{{Name: "setup", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("4500m")}}}}
	p.Spec.Overhead = core.ResourceList{core.ResourceCPU: resource.MustParse("50m")}
	in := argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}
	if got := project(t, in).Diagnostic.ResourceWait; got == nil || got.Request != 4550 {
		t.Fatal("request ignored init peak or overhead", got)
	}
	p.Spec.Resources = &core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("5")}}
	if got := project(t, in).Diagnostic.ResourceWait; got == nil || got.Request != 5050 {
		t.Fatal("request ignored Pod-level resources", got)
	}
	p.CreationTimestamp = meta.Time{}
	if got := project(t, in).Diagnostic.ResourceWait; got != nil {
		t.Fatal("missing creation time became a long wait", got)
	}
}
