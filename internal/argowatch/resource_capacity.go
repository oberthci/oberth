package argowatch

import core "k8s.io/api/core/v1"

// ResourceCapacity holds per-resource maxima across nodes for advisories.
// A maximum is an observation, not a promise that a particular Pod will fit.
type ResourceCapacity struct {
	Largest core.ResourceList
	Nodes   []*core.Node
}

// ObserveResources computes a snapshot from cached native data.
func ObserveResources(nodes []*core.Node) ResourceCapacity {
	out := ResourceCapacity{Largest: core.ResourceList{}}
	for _, node := range nodes {
		out.Nodes = append(out.Nodes, node.DeepCopy())
		for _, name := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
			alloc := node.Status.Allocatable[name]
			if alloc.Cmp(out.Largest[name]) > 0 {
				out.Largest[name] = alloc.DeepCopy()
			}
		}
	}
	return out
}
