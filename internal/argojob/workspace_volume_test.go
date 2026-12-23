package argojob_test

import (
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func pinnedWorkspace() argojob.Projection {
	w := nativeWorkflow()
	n := nativeNode("one", ".build", wf.NodePending, 1)
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 0)
	const message = "0/2 nodes are available: 1 Insufficient cpu, 1 node(s) didn't match PersistentVolume's node affinity."
	p.Status = core.PodStatus{Phase: core.PodPending, Conditions: []core.PodCondition{{Type: core.PodScheduled, Status: core.ConditionFalse, Reason: "Unschedulable", Message: message}}}
	p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceCPU: resource.MustParse("4")}
	p.Spec.Volumes = []core.Volume{{Name: "work", VolumeSource: core.VolumeSource{PersistentVolumeClaim: &core.PersistentVolumeClaimVolumeSource{ClaimName: "workspace"}}}}
	pv := &core.PersistentVolume{ObjectMeta: meta.ObjectMeta{Name: "work-volume"}, Spec: core.PersistentVolumeSpec{NodeAffinity: &core.VolumeNodeAffinity{Required: &core.NodeSelector{NodeSelectorTerms: []core.NodeSelectorTerm{{MatchFields: []core.NodeSelectorRequirement{{Key: "metadata.name", Operator: core.NodeSelectorOpIn, Values: []string{"small"}}}}}}}}}
	nodes := []*core.Node{{ObjectMeta: meta.ObjectMeta{Name: "small"}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("2")}}}, {ObjectMeta: meta.ObjectMeta{Name: "large"}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("10")}}}}
	return argojob.Projection{Workflow: w, Pods: []*core.Pod{p}, Nodes: nodes, WorkspaceVolumes: map[string]*core.PersistentVolume{"workspace": pv}, Plan: admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build"}}}}
}
func TestVolumePinnedToSmallNodeExplainsRequestAndAllocatable(t *testing.T) {
	in := pinnedWorkspace()
	w, n := in.Workflow, in.Workflow.Status.Nodes["one"]
	nodes, pv := in.Nodes, in.WorkspaceVolumes["workspace"]
	message := in.Pods[0].Status.Conditions[0].Message
	out := project(t, in)
	s := out.Steps[0]
	if out.Reason != s.DisplayReason || s.DisplayReason != "small: CPU 4>2 allocatable" || !strings.Contains(s.Detail, "Volume work-volume is pinned to node small: cpu request 4 exceeds allocatable 2.") || !strings.Contains(s.Detail, message) {
		t.Fatalf("misleading volume wait: %+v", s)
	}
	// A Pod informer update can lag the terminal workflow observation.
	n.Phase = wf.NodeSucceeded
	w.Status.Nodes[n.ID] = n
	if got := project(t, in).Steps[0].DisplayReason; got != "passed" {
		t.Fatal("stale Pod wait replaced completed step", got)
	}
	n.Phase = wf.NodePending
	w.Status.Nodes[n.ID] = n
	nodes[0].Status.Allocatable[core.ResourceCPU] = resource.MustParse("4")
	peer := nativePod(w, nativeNode("peer", ".peer", wf.NodeRunning, 1), 0)
	peer.Spec.NodeName, peer.Status.Phase = "small", core.PodRunning
	in.Pods = append(in.Pods, peer)
	if got := project(t, in).Steps[0]; got.DisplayReason != "small: CPU 4=4 allocatable" || !strings.Contains(got.Detail, "cpu request 4 equals allocatable 4.") {
		t.Fatal("lost exact-capacity pin", got)
	}
	nodes[0].Status.Allocatable[core.ResourceCPU] = resource.MustParse("2")
	// A topology with a fitting node is an ordinary temporary resource wait.
	pv.Spec.NodeAffinity.Required.NodeSelectorTerms[0].MatchFields[0].Values = append(pv.Spec.NodeAffinity.Required.NodeSelectorTerms[0].MatchFields[0].Values, "large")
	if got := project(t, in).Steps[0].DisplayReason; got != "not enough CPU on any node" {
		t.Fatal("claimed permanent undersizing for movable volume", got)
	}
}

func TestVolumePinnedStorageRequest(t *testing.T) {
	in := pinnedWorkspace()
	p := in.Pods[0]
	p.Spec.Containers[0].Resources.Requests = core.ResourceList{core.ResourceEphemeralStorage: resource.MustParse("4Gi")}
	p.Status.Conditions[0].Message = strings.ReplaceAll(p.Status.Conditions[0].Message, "Insufficient cpu", "Insufficient ephemeral-storage")
	in.Nodes[0].Status.Allocatable[core.ResourceEphemeralStorage] = resource.MustParse("2Gi")
	in.Nodes[1].Status.Allocatable[core.ResourceEphemeralStorage] = resource.MustParse("10Gi")
	got := project(t, in).Steps[0]
	if got.DisplayReason != "small: storage 4Gi>2Gi allocatable" || !strings.Contains(got.Detail, "ephemeral-storage request 4Gi exceeds allocatable 2Gi.") {
		t.Fatal(got)
	}
}

func TestVolumePinnedToBusyNodeNamesCapacityAndKeepsWaiting(t *testing.T) {
	for _, tc := range []struct {
		name                         core.ResourceName
		request, allocatable, reason string
	}{
		{core.ResourceCPU, "4", "10", "small: CPU 4<10 allocatable"},
		{core.ResourceEphemeralStorage, "2Gi", "4Gi", "small: storage 2Gi<4Gi allocatable"},
		{"hugepages-2Mi", "2Mi", "4Mi", "small: hugepages-2Mi 2Mi<4Mi allocatable"},
		{"example.org/dev", "1", "2", "small: example.org/dev 1<2 allocatable"},
		{core.ResourceMemory, "9280Mi", "9606Mi", "small: memory 9280Mi<9606Mi allocatable"},
	} {
		t.Run(string(tc.name), func(t *testing.T) {
			in := pinnedWorkspace()
			p := in.Pods[0]
			p.Spec.Containers[0].Resources.Requests = core.ResourceList{tc.name: resource.MustParse(tc.request)}
			p.Status.Conditions[0].Message = strings.ReplaceAll(p.Status.Conditions[0].Message, "Insufficient cpu", "Insufficient "+string(tc.name))
			in.Nodes[0].Status.Allocatable = core.ResourceList{tc.name: resource.MustParse(tc.allocatable)}
			peer := nativePod(in.Workflow, nativeNode("peer", ".peer", wf.NodeRunning, 1), 0)
			peer.Spec.NodeName, peer.Status.Phase = "small", core.PodRunning
			in.Pods = append(in.Pods, peer)
			out := project(t, in)
			s := out.Steps[0]
			if out.Status == stepmodel.RunFailed || s.Status != stepmodel.StepQueued || out.Failure != nil || s.FailureClass == stepmodel.FailureInfrastructure {
				t.Fatalf("temporary shortage failed: %+v", out)
			}
			if out.Reason != tc.reason || s.DisplayReason != tc.reason || !stepmodel.NativeWait(tc.reason) {
				t.Fatalf("lost pin: %+v", out)
			}
			for _, want := range []string{"work-volume", "small", tc.request, tc.allocatable, p.Status.Conditions[0].Message} {
				if !strings.Contains(s.Detail, want) {
					t.Fatalf("missing %s: %+v", want, s)
				}
			}
		})
	}
}
