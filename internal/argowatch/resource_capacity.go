package argowatch

import (
	"fmt"
	"strings"

	core "k8s.io/api/core/v1"
	resources "k8s.io/component-helpers/resource"
)

// ResourceCapacity holds per-resource maxima across nodes. Free is absent unless the
// observer has a complete inventory of all namespaces' Pods, including non-run Pods.
// A maximum is an observation, not a promise that a particular Pod will fit.
type ResourceCapacity struct {
	Largest core.ResourceList
	Free    core.ResourceList
}

// ObserveResources computes a snapshot from cached native data. A nil pod inventory means
// incomplete coverage; an empty, non-nil inventory means no Pods consume requests.
func ObserveResources(nodes []*core.Node, pods []*core.Pod) ResourceCapacity {
	out := ResourceCapacity{Largest: core.ResourceList{}}
	if pods != nil {
		out.Free = core.ResourceList{}
	}
	used := nodeRequests(pods)
	for _, node := range nodes {
		observeNodeResources(&out, node, used[node.Name])
	}
	return out
}

func nodeRequests(pods []*core.Pod) map[string]core.ResourceList {
	used := map[string]core.ResourceList{}
	for _, pod := range pods {
		if pod.Spec.NodeName == "" || pod.Status.Phase == core.PodSucceeded || pod.Status.Phase == core.PodFailed {
			continue
		}
		if used[pod.Spec.NodeName] == nil {
			used[pod.Spec.NodeName] = core.ResourceList{}
		}
		for name, value := range resources.PodRequests(pod, resources.PodResourcesOptions{}) {
			total := used[pod.Spec.NodeName][name]
			total.Add(value)
			used[pod.Spec.NodeName][name] = total
		}
	}
	return used
}

func observeNodeResources(out *ResourceCapacity, node *core.Node, used core.ResourceList) {
	for _, name := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
		alloc, found := node.Status.Allocatable[name]
		if !found {
			continue
		}
		if alloc.Cmp(out.Largest[name]) > 0 {
			out.Largest[name] = alloc.DeepCopy()
		}
		if out.Free == nil {
			continue
		}
		free := alloc.DeepCopy()
		free.Sub(used[name])
		if free.Sign() < 0 {
			free.Set(0)
		}
		if previous, exists := out.Free[name]; !exists || free.Cmp(previous) > 0 {
			out.Free[name] = free
		}
	}
}

// Waiting returns a whole, bounded reason for a scheduler resource refusal.
func (s ResourceCapacity) Waiting(pod *core.Pod, message string) string {
	requests := resources.PodRequests(pod, resources.PodResourcesOptions{})
	for _, name := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
		if !strings.Contains(strings.ToLower(message), "insufficient "+string(name)) {
			continue
		}
		label := "CPU"
		if name == core.ResourceMemory {
			label = "memory"
		}
		fallback := "not enough " + label + " on any node"
		free, known := s.Free[name]
		need := requests[name]
		if !known || need.Sign() <= 0 {
			return fallback
		}
		reason := fmt.Sprintf("needs %s CPU; %s free", cpuCores(need.AsApproximateFloat64()), cpuCores(free.AsApproximateFloat64()))
		if name == core.ResourceMemory {
			reason = fmt.Sprintf("needs %s GiB memory; %s GiB free", gib(need.AsApproximateFloat64()), gib(free.AsApproximateFloat64()))
		}
		if len(reason) <= 40 {
			return reason
		}
		return fallback
	}
	return ""
}

func gib(bytes float64) string { return strings.TrimSuffix(fmt.Sprintf("%.3f", bytes/(1<<30)), ".000") }

func cpuCores(value float64) string {
	if value > 0 && value < 0.1 {
		return fmt.Sprintf("%.3f", value)
	}
	return fmt.Sprintf("%.1f", value)
}
