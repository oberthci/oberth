package argowatch

import (
	core "k8s.io/api/core/v1"
	"k8s.io/client-go/tools/cache"
)

// PodsOnNode returns copies from the existing pipeline-namespace Pod watch.
// Occupancy is advisory evidence; these observations grant no authority.
func (h *Hub) PodsOnNode(node string) []*core.Pod {
	objects, err := h.pods.GetIndexer().ByIndex("node", node)
	if err != nil {
		return nil
	}
	var pods []*core.Pod
	for _, object := range objects {
		p := object.(*core.Pod)
		if p.Namespace == h.namespace {
			pods = append(pods, p.DeepCopy())
		}
	}
	return pods
}

// UnassignedPods returns Pending peers whose binding may still be in flight.
// Use the existing namespace index; scheduling and ownership stay with the caller.
func (h *Hub) UnassignedPods() []*core.Pod {
	objects, err := h.pods.GetIndexer().ByIndex(cache.NamespaceIndex, h.namespace)
	if err != nil {
		return nil
	}
	var pods []*core.Pod
	for _, object := range objects {
		p := object.(*core.Pod)
		if p.Spec.NodeName == "" && p.Status.Phase == core.PodPending {
			pods = append(pods, p.DeepCopy())
		}
	}
	return pods
}
