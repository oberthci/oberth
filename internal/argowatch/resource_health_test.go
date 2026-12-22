package argowatch

import (
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"
)

type syncedResourceInformer struct{ cache.SharedIndexInformer }

func (syncedResourceInformer) HasSynced() bool { return true }

func TestUnhealthyNodeInventoryOmitsPlacementEvidence(t *testing.T) {
	h := &Hub{nodes: syncedResourceInformer{}, resources: ObserveResources([]*core.Node{{ObjectMeta: meta.ObjectMeta{Name: "node-a"}}})}
	if nodes := h.ResourceSnapshot().Nodes; len(nodes) != 0 {
		t.Fatal("unhealthy inventory leaked stale placement nodes", nodes)
	}
	h.healthy[2] = true
	if nodes := h.ResourceSnapshot().Nodes; len(nodes) != 1 || nodes[0].Name != "node-a" {
		t.Fatal("healthy inventory lost placement nodes", nodes)
	}
}
