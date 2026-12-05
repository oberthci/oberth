package argowatch_test

import (
	"reflect"
	"testing"

	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func requestPod(cpu, memory string) *core.Pod {
	return &core.Pod{Spec: core.PodSpec{Containers: []core.Container{{Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse(cpu), core.ResourceMemory: resource.MustParse(memory)}}}}}}
}

func TestResourceFreeUsesAllNonTerminalAssignedRequests(t *testing.T) {
	node := &core.Node{ObjectMeta: meta.ObjectMeta{Name: "node"}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("10500m"), core.ResourceMemory: resource.MustParse("16Gi")}}}
	used := requestPod("6300m", "10Gi")
	used.Namespace = "other-workload"
	used.Spec.NodeName = node.Name
	// Kubernetes uses the init maximum, sums persistent sidecars, and includes overhead.
	used.Spec.InitContainers = []core.Container{{Resources: core.ResourceRequirements{Requests: core.ResourceList{core.ResourceCPU: resource.MustParse("9")}}}}
	used.Spec.Overhead = core.ResourceList{core.ResourceCPU: resource.MustParse("300m"), core.ResourceMemory: resource.MustParse("4Gi")}
	finished := requestPod("10", "15Gi")
	finished.Spec.NodeName = node.Name
	finished.Status.Phase = core.PodSucceeded
	unassigned := requestPod("10", "15Gi")
	before := used.DeepCopy()
	snapshot := argowatch.ObserveResources([]*core.Node{node}, []*core.Pod{used, finished, unassigned})
	want := requestPod("3020m", "4Gi")
	for _, tc := range []struct{ message, expected string }{
		{"0/1 nodes are available: 1 Insufficient cpu.", "needs 3.0 CPU; 1.2 free"},
		{"0/1 nodes are available: 1 Insufficient memory.", "needs 4 GiB memory; 2 GiB free"},
	} {
		if got := snapshot.Waiting(want, tc.message); got != tc.expected || len(got) > 40 {
			t.Fatalf("got %q, want %q", got, tc.expected)
		}
	}
	if !reflect.DeepEqual(before, used) {
		t.Fatal("observing requests mutated a Pod")
	}
}

func TestResourceWaitFallbackAndNodeMaximum(t *testing.T) {
	p := requestPod("3020m", "4Gi")
	for _, tc := range []struct{ message, want string }{
		{"Insufficient cpu", "not enough CPU on any node"},
		{"Insufficient memory", "not enough memory on any node"},
		{"untolerated taint", ""},
	} {
		if got := (argowatch.ResourceCapacity{}).Waiting(p, tc.message); got != tc.want {
			t.Fatalf("%q != %q", got, tc.want)
		}
	}
	nodes := []*core.Node{{ObjectMeta: meta.ObjectMeta{Name: "small"}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("2")}}}, {ObjectMeta: meta.ObjectMeta{Name: "large"}, Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("10")}}}}
	snapshot := argowatch.ObserveResources(nodes, []*core.Pod{})
	if got := snapshot.Waiting(p, "Insufficient cpu"); got != "needs 3.0 CPU; 10.0 free" {
		t.Fatal(got)
	}
	if free := argowatch.ObserveResources(nodes, nil).Free; free != nil {
		t.Fatal("incomplete inventory claimed free capacity", free)
	}
}

func TestSmallCPURequestDoesNotRoundToZero(t *testing.T) {
	snapshot := argowatch.ResourceCapacity{Free: core.ResourceList{core.ResourceCPU: resource.MustParse("0")}}
	if got := snapshot.Waiting(requestPod("1m", "4Gi"), "Insufficient cpu"); got != "needs 0.001 CPU; 0.0 free" {
		t.Fatal(got)
	}
}
