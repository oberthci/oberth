package argojob

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	podresource "k8s.io/component-helpers/resource"
	"strings"
)

// PodScheduled carries the scheduler's FailedScheduling diagnosis. Keep its full
// message in detail and replace only the generic current waiting reason.
func resourceDiagnosis(d diagnosis, pod *core.Pod) diagnosis {
	if pod == nil || pod.Status.Phase != core.PodPending || d.reason != reasonNode {
		return d
	}
	message := strings.ToLower(d.detail)
	switch {
	case strings.Contains(message, "insufficient cpu"):
		d.reason = "not enough CPU on any node"
	case strings.Contains(message, "insufficient memory"):
		d.reason = "not enough memory on any node"
	}
	return d
}

func resourceWaitFact(pod *core.Pod, reason string) *stepmodel.ResourceWaitFact {
	if pod == nil || pod.Status.Phase != core.PodPending || pod.CreationTimestamp.IsZero() || !stepmodel.ResourceWait(reason) {
		return nil
	}
	name := core.ResourceCPU
	if reason == "not enough memory on any node" {
		name = core.ResourceMemory
	}
	requests := podresource.PodRequests(pod, podresource.PodResourcesOptions{})
	fact := &stepmodel.ResourceWaitFact{Since: pod.CreationTimestamp.UTC(), Resource: string(name), Request: resourceWaitValue(requests[name], name)}
	if fact.Request <= 0 {
		return nil
	}
	return fact
}

// ResourceAllocatable reads per-resource maxima from the existing node cache.
// These quantities do not describe spare capacity or one node's combined fit.
func (e *Executor) ResourceAllocatable() (cpuMillis, memoryBytes int64) {
	allocatable := e.nodeAllocatable()
	return resourceWaitValue(allocatable[core.ResourceCPU], core.ResourceCPU), resourceWaitValue(allocatable[core.ResourceMemory], core.ResourceMemory)
}

func resourceWaitValue(quantity resource.Quantity, name core.ResourceName) int64 {
	if name == core.ResourceCPU {
		return quantity.MilliValue()
	}
	return quantity.Value()
}
