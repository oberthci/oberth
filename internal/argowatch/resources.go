package argowatch

import (
	core "k8s.io/api/core/v1"
)

// Refresh on informer changes, never during a check or read request. The workflow
// Pod watch excludes other workloads, so it cannot establish node free capacity.
func (h *Hub) refreshResources() {
	if h.nodes == nil {
		return
	}
	var nodes []*core.Node
	for _, object := range h.nodes.GetStore().List() {
		nodes = append(nodes, object.(*core.Node))
	}
	snapshot := ObserveResources(nodes)
	h.mu.Lock()
	h.resources = snapshot
	h.mu.Unlock()
}
func (h *Hub) ResourceSnapshot() ResourceCapacity {
	h.mu.RLock()
	defer h.mu.RUnlock()
	if h.nodes == nil || !h.healthy[2] || !h.nodes.HasSynced() {
		return ResourceCapacity{}
	}
	return ObserveResources(h.resources.Nodes)
}

// Preserve scheduling quantities for placement and resource advisories.
func resourceAllocatable(input core.ResourceList) core.ResourceList {
	if input == nil {
		return nil
	}
	out := core.ResourceList{}
	for name, quantity := range input {
		out[name] = quantity.DeepCopy()
	}
	return out
}
