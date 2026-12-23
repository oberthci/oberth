package argojob_test

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
)

func splitWorkspace(in *argojob.Projection) {
	pv := in.WorkspaceVolumes["workspace"].DeepCopy()
	pv.Name = "cache-volume"
	pv.Spec.NodeAffinity.Required.NodeSelectorTerms[0].MatchFields[0].Values = []string{"large"}
	in.WorkspaceVolumes["cache"] = pv
	in.Pods[0].Spec.Volumes = append(in.Pods[0].Spec.Volumes, core.Volume{Name: "cache", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "cache"}}})
}

func pinnedRunOccupant(in *argojob.Projection) *core.Pod {
	peer := nativePod(in.Workflow, nativeNode("peer", ".peer", wf.NodeRunning, 1), 0)
	peer.Spec.NodeName, peer.Status.Phase = "small", core.PodRunning
	in.Pods = append(in.Pods, peer)
	return peer
}

func TestBoundVolumeRefusalRejectsSplitNodes(t *testing.T) {
	for _, memory := range []bool{false, true} {
		in := pinnedWorkspace()
		in.Nodes[0].Status.Allocatable[core.ResourceCPU] = resource.MustParse("10")
		splitWorkspace(&in)
		if memory {
			in.Pods[0].Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("6Gi")}
			in.Pods[0].Status.Conditions[0].Message = "0/3 nodes are available: 1 Insufficient memory, 2 node(s) did not match PersistentVolume node affinity"
			third := in.WorkspaceVolumes["workspace"].DeepCopy()
			third.Name = "artifacts-volume"
			in.WorkspaceVolumes["artifacts"] = third
			in.Pods[0].Spec.Volumes = append(in.Pods[0].Spec.Volumes, core.Volume{Name: "artifacts", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "artifacts"}}})
		}
		out := project(t, in)
		assertSplitVolumeRefusal(t, out, memory)
		// A common eligible node removes the permanent conflict.
		in.WorkspaceVolumes["cache"].Spec.NodeAffinity.Required.NodeSelectorTerms[0].MatchFields[0].Values = []string{"small"}
		in.Nodes[0].Status.Allocatable[core.ResourceMemory] = resource.MustParse("8Gi")
		pinnedRunOccupant(&in)
		if got := project(t, in); got.Status == stepmodel.RunFailed || got.Steps[0].Status != stepmodel.StepQueued || got.Failure != nil {
			t.Fatal("overlapping affinities refused", got)
		}
	}
}

func assertSplitVolumeRefusal(t *testing.T, out argojob.Observation, memory bool) {
	t.Helper()
	if out.Status != stepmodel.RunFailed || out.Steps[0].Status != stepmodel.StepFailed || out.Reason != "volumes bound to different nodes" || out.Failure == nil || out.Failure.Retry.Action != stepmodel.RetryNone {
		t.Fatalf("impossible binding kept waiting: %+v", out)
	}
	for _, want := range []string{"work-volume", "cache-volume", "small", "large"} {
		if !strings.Contains(out.Steps[0].Detail, want) {
			t.Fatalf("missing %s: %+v", want, out.Steps[0])
		}
	}
	if memory && !strings.Contains(out.Steps[0].Detail, "artifacts-volume") {
		t.Fatal(out.Steps[0].Detail)
	}
}

func TestBoundVolumeRefusalRejectsAboveAllocatable(t *testing.T) {
	for _, name := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
		in := pinnedWorkspace()
		in.Pods[0].Spec.Containers[0].Resources.Requests = core.ResourceList{name: resource.MustParse("5")}
		in.Nodes[0].Status.Allocatable = core.ResourceList{name: resource.MustParse("4")}
		out := project(t, in)
		if out.Status != stepmodel.RunFailed || out.Steps[0].Status != stepmodel.StepFailed || out.Failure == nil || out.Failure.Class != stepmodel.FailureInfrastructure {
			t.Fatalf("undersized node kept waiting: %+v", out)
		}
		if !strings.Contains(out.Steps[0].Detail, "work-volume") || !strings.Contains(out.Steps[0].Detail, "request 5 exceeds allocatable 4") {
			t.Fatal(out.Steps[0])
		}
		// An own-run occupant can release room for an exactly fitting request.
		in.Nodes[0].Status.Allocatable[name] = resource.MustParse("5")
		pinnedRunOccupant(&in)
		if got := project(t, in); got.Status == stepmodel.RunFailed {
			t.Fatal("exact capacity refused", got)
		}
	}
}

func TestBoundVolumeRefusalKeepsTemporaryShortage(t *testing.T) {
	in := pinnedWorkspace()
	p := in.Pods[0]
	p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("9280Mi")}
	p.Status.Conditions[0].Message = "0/2 nodes are available: 1 Insufficient memory, 1 node(s) did not match PersistentVolume node affinity"
	in.Nodes[0].Status.Allocatable = core.ResourceList{core.ResourceMemory: resource.MustParse("9606Mi")}
	// Requests from another Pod of this run can be released when it ends.
	peer := pinnedRunOccupant(&in)
	peer.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceMemory: resource.MustParse("837Mi")}
	out := project(t, in)
	if out.Status == stepmodel.RunFailed || out.Steps[0].Status != stepmodel.StepQueued || out.Failure != nil {
		t.Fatalf("temporary shortage ended run: %+v", out)
	}
	// Removing room from allocatable changes the deciding rule to permanent refusal.
	in.Nodes[0].Status.Allocatable[core.ResourceMemory] = resource.MustParse("8769Mi")
	if got := project(t, in); got.Status != stepmodel.RunFailed {
		t.Fatal("below request did not refuse", got)
	}
}

func TestBoundVolumeRefusalNeedsCurrentOwnedEvidence(t *testing.T) {
	for _, change := range []func(*argojob.Projection){
		func(in *argojob.Projection) { in.Pods[0].Spec.NodeName = "small" },
		func(in *argojob.Projection) { in.WorkspaceVolumes = nil },
		func(in *argojob.Projection) { in.Nodes = nil },
		func(in *argojob.Projection) { in.Pods[0].OwnerReferences[0].UID = "foreign" },
		func(in *argojob.Projection) {
			n := in.Workflow.Status.Nodes["one"]
			n.Phase = wf.NodeSucceeded
			in.Workflow.Status.Nodes[n.ID] = n
		},
	} {
		in := pinnedWorkspace()
		splitWorkspace(&in)
		change(&in)
		if out := project(t, in); out.Status == stepmodel.RunFailed {
			t.Fatal("uncertain or stale evidence refused", out)
		}
	}
}

func TestBoundVolumeRefusalSurvivesPodRemoval(t *testing.T) {
	in := pinnedWorkspace()
	splitWorkspace(&in)
	first := project(t, in)
	in.Previous, in.PreviousNodes = first.Steps, first.Nodes
	in.Pods, in.WorkspaceVolumes, in.Nodes = nil, nil, nil
	for _, phase := range []wf.NodePhase{wf.NodePending, wf.NodeFailed} {
		n := in.Workflow.Status.Nodes["one"]
		n.Phase = phase
		n.Message = "terminated"
		in.Workflow.Status.Nodes[n.ID] = n
		if phase == wf.NodeFailed {
			in.Workflow.Status.Phase = wf.WorkflowFailed
		}
		out := project(t, in)
		if out.Status != stepmodel.RunFailed || out.Reason != "volumes bound to different nodes" || !strings.Contains(out.Steps[0].Detail, "cache-volume") {
			t.Fatalf("refusal lost after Pod collection: %+v", out)
		}
	}
}

func TestBoundVolumeRefusalCountsWholePodRequest(t *testing.T) {
	in := pinnedWorkspace()
	p := in.Pods[0]
	in.Nodes[0].Status.Allocatable[core.ResourceCPU] = resource.MustParse("4")
	p.Spec.Containers[0].Resources.Requests[core.ResourceCPU] = resource.MustParse("3500m")
	p.Spec.Containers = append(p.Spec.Containers, core.Container{Name: "wait", Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("400m")}}})
	p.Spec.Overhead = core.ResourceList{core.ResourceCPU: resource.MustParse("200m")}
	out := project(t, in)
	if out.Status != stepmodel.RunFailed || !strings.Contains(out.Steps[0].Detail, "cpu request 4100m exceeds allocatable 4") {
		t.Fatal("sidecar or overhead ignored", out)
	}
	p.Spec.Overhead = nil
	pinnedRunOccupant(&in)
	if out := project(t, in); out.Status == stepmodel.RunFailed {
		t.Fatal("room for whole Pod refused", out)
	}
}
