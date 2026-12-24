package argojob_test

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// Step B (6Gi) fits the 9606Mi volume node by raw allocatable; it is
// unschedulable now only because something else holds memory there.
func reviewPinned() argojob.Projection {
	in := pinnedWorkspace()
	in.Nodes[0].Status.Allocatable = core.ResourceList{core.ResourceMemory: resource.MustParse("9606Mi")}
	in.Nodes[1].Status.Allocatable = core.ResourceList{core.ResourceMemory: resource.MustParse("4Gi")}
	in.Pods[0].Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("6Gi")}
	in.Pods[0].Status.Conditions[0].Message = "0/2 nodes are available: 1 Insufficient memory, 1 node(s) didn't match PersistentVolume's node affinity."
	in.Pods[0].Status.Conditions[0].LastTransitionTime = meta.NewTime(time.Unix(100, 0))
	return in
}

func reviewAssertWaits(t *testing.T, in argojob.Projection) {
	t.Helper()
	out := project(t, in)
	if out.Status == stepmodel.RunFailed || out.Steps[0].Status == stepmodel.StepFailed {
		t.Fatalf("would-fit-later step failed at once: status=%s step=%s reason=%q detail=%q", out.Status, out.Steps[0].Status, out.Steps[0].DisplayReason, out.Steps[0].Detail)
	}
	t.Logf("waits: step=%s reason=%q", out.Steps[0].Status, out.Steps[0].DisplayReason)
}

// S1: parallel step A of the SAME run held the memory and has just ended
// (Succeeded at t=200); B's PodScheduled condition (t=100) is the scheduler's
// stale verdict from while A was running. The scheduler has not retried B yet.
func TestReviewSameRunPeerJustEnded(t *testing.T) {
	in := reviewPinned()
	a := nativePod(in.Workflow, nativeNode("a", ".a", wf.NodeSucceeded, 50), 0)
	a.Spec.NodeName, a.Status.Phase = "small", core.PodSucceeded
	a.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("6Gi")}
	a.Status.ContainerStatuses[0].State.Terminated.FinishedAt = meta.NewTime(time.Unix(200, 0))
	in.Workflow.Status.Nodes["a"] = nativeNode("a", ".a", wf.NodeSucceeded, 50)
	in.Pods = append(in.Pods, a)
	reviewAssertWaits(t, in)
}

// S2: another Oberth run in the same pipeline namespace (e.g. a second
// branch of a repository sharing one bound cache claim) holds the memory.
func TestReviewOtherOberthRunHoldsNode(t *testing.T) {
	in := reviewPinned()
	other := nativeWorkflow()
	other.Name, other.UID = "run-0002", types.UID("other-workflow-uid")
	p := nativePod(other, nativeNode("x", ".x", wf.NodeRunning, 1), 0)
	p.Spec.NodeName, p.Status.Phase = "small", core.PodRunning
	p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("6Gi")}
	in.Pods = append(in.Pods, p)
	reviewAssertWaits(t, in)
}

// S3: the volume node is cordoned (drain); the other node is too small.
// The aggregate message's "Insufficient memory" belongs to the OTHER node.
func TestReviewCordonedVolumeNode(t *testing.T) {
	in := reviewPinned()
	in.Nodes[0].Spec.Unschedulable = true
	in.Pods[0].Status.Conditions[0].Message = "0/2 nodes are available: 1 Insufficient memory, 1 node(s) were unschedulable. preemption: 0/2 nodes are available: 2 Preemption is not helpful for scheduling."
	reviewAssertWaits(t, in)
}
