package argowatch_test

import (
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"testing"
)

func TestResourceNodeMaxima(t *testing.T) {
	nodes := []*core.Node{
		{Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("2"), core.ResourceMemory: resource.MustParse("16Gi")}}},
		{Status: core.NodeStatus{Allocatable: core.ResourceList{core.ResourceCPU: resource.MustParse("10"), core.ResourceMemory: resource.MustParse("4Gi")}}},
	}
	snapshot := argowatch.ObserveResources(nodes)
	for name, want := range (core.ResourceList{core.ResourceCPU: resource.MustParse("10"), core.ResourceMemory: resource.MustParse("16Gi")}) {
		if got := snapshot.Largest[name]; got.Cmp(want) != 0 {
			t.Fatal(name, got, want)
		}
	}
	snapshot.Largest[core.ResourceCPU] = resource.MustParse("1")
	if got := nodes[1].Status.Allocatable[core.ResourceCPU]; got.Cmp(resource.MustParse("10")) != 0 {
		t.Fatal("snapshot mutated node")
	}
}
