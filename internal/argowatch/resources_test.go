package argowatch_test

import (
	"context"
	"testing"
	"testing/synctest"

	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestResourceSnapshotUsesInformerWithoutRequestReads(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, kube := liveNodeInformer(t, 30)
		node, err := kube.CoreV1().Nodes().Get(t.Context(), "assigned", meta.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		node.Status.Allocatable = core.ResourceList{core.ResourceCPU: resource.MustParse("10500m"), core.ResourceMemory: resource.MustParse("16Gi")}
		if _, err = kube.CoreV1().Nodes().UpdateStatus(t.Context(), node, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done, ready := make(chan struct{}), make(chan struct{})
		go func() { defer close(done); _ = h.Run(ctx, func() { close(ready) }) }()
		<-ready
		synctest.Wait()
		before := len(kube.Actions())
		for range 100 {
			snapshot := h.ResourceSnapshot()
			cpu := snapshot.Largest[core.ResourceCPU]
			if cpu.Cmp(resource.MustParse("10500m")) != 0 {
				t.Fatal("incorrect or incomplete capacity published", snapshot)
			}
			snapshot.Largest[core.ResourceCPU] = resource.MustParse("1")
			assertAssignedResourceNode(t, snapshot.Nodes)
			snapshot.Nodes[0].Status.Allocatable[core.ResourceCPU] = resource.MustParse("1")
		}
		if len(kube.Actions()) != before {
			t.Fatal("request issued native reads")
		}
		node.ResourceVersion = "2"
		node.Status.Allocatable[core.ResourceCPU] = resource.MustParse("8")
		if _, err = kube.CoreV1().Nodes().UpdateStatus(ctx, node, meta.UpdateOptions{}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		cpu := h.ResourceSnapshot().Largest[core.ResourceCPU]
		if cpu.Cmp(resource.MustParse("8")) != 0 {
			t.Fatal("node change left stale capacity", cpu)
		}
		if err = kube.CoreV1().Nodes().Delete(ctx, node.Name, meta.DeleteOptions{}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(h.ResourceSnapshot().Largest) != 0 {
			t.Fatal("deleted node capacity survived")
		}
		cancel()
		<-done
	})
}

func assertAssignedResourceNode(t *testing.T, nodes []*core.Node) {
	t.Helper()
	if len(nodes) != 1 || nodes[0].Name != "assigned" {
		t.Fatal("per-node resources missing", nodes)
	}
}
