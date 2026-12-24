package argowatch

import (
	"testing"

	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/cache"
)

func TestVolumeNodePodsUseExistingNamespaceAndNodeIndex(t *testing.T) {
	pods := cache.NewSharedIndexInformer(&cache.ListWatch{}, &core.Pod{}, 0, cache.Indexers{"node": podNodeIndex})
	h := &Hub{namespace: "ci", pods: pods}
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "peer", Namespace: "ci", Labels: map[string]string{"workflows.argoproj.io/workflow": "another-run"}}, Spec: core.PodSpec{NodeName: "volume-node"}, Status: core.PodStatus{Phase: core.PodRunning}}
	for _, variant := range []string{"own", "other node", "other namespace"} {
		pod := p.DeepCopy()
		pod.Name = variant
		switch variant {
		case "other node":
			pod.Spec.NodeName = "elsewhere"
		case "other namespace":
			pod.Namespace = "elsewhere"
		}
		if err := pods.GetIndexer().Add(pod); err != nil {
			t.Fatal(err)
		}
	}
	got := h.PodsOnNode("volume-node")
	if len(got) != 1 || got[0].Name != "own" {
		t.Fatalf("wrong occupancy: %+v", got)
	}
	got[0].Name = "changed"
	if h.PodsOnNode("volume-node")[0].Name != "own" {
		t.Fatal("mutable Pod escaped")
	}
	if len(h.PodsOnNode("empty")) != 0 {
		t.Fatal("unassigned node gained occupancy")
	}
}

func TestNodeCachePreservesCordonForPinnedVolume(t *testing.T) {
	node := &core.Node{ObjectMeta: meta.ObjectMeta{Name: "volume-node"}, Spec: core.NodeSpec{Unschedulable: true}}
	if !compactNode(node).Spec.Unschedulable {
		t.Fatal("cordoned flag lost")
	}
	before, err := NodeFactsFingerprint(node)
	if err != nil {
		t.Fatal(err)
	}
	node.Spec.Unschedulable = false
	after, err := NodeFactsFingerprint(node)
	if err != nil || before == after {
		t.Fatal("cordon change was suppressed", err)
	}
}

func TestVolumeUnassignedPodsUseExistingNamespaceIndex(t *testing.T) {
	pods := cache.NewSharedIndexInformer(&cache.ListWatch{}, &core.Pod{}, 0, cache.Indexers{cache.NamespaceIndex: cache.MetaNamespaceIndexFunc})
	h := &Hub{namespace: "ci", pods: pods}
	for _, variant := range []string{"binding", "assigned", "finished", "other namespace"} {
		p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: variant, Namespace: "ci"}, Status: core.PodStatus{Phase: core.PodPending}}
		switch variant {
		case "assigned":
			p.Spec.NodeName = "volume-node"
		case "finished":
			p.Status.Phase = core.PodSucceeded
		case "other namespace":
			p.Namespace = "elsewhere"
		}
		if err := pods.GetIndexer().Add(p); err != nil {
			t.Fatal(err)
		}
	}
	got := h.UnassignedPods()
	if len(got) != 1 || got[0].Name != "binding" {
		t.Fatalf("wrong binding candidates: %+v", got)
	}
	got[0].Name = "changed"
	if h.UnassignedPods()[0].Name != "binding" {
		t.Fatal("mutable Pod escaped")
	}
}
