package argojob

import (
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	resources "k8s.io/component-helpers/resource"
)

// PodScheduled carries the scheduler's FailedScheduling diagnosis. Keep its full
// message in detail and replace only the generic current waiting reason.
func resourceDiagnosis(d diagnosis, pod *core.Pod) diagnosis {
	if pod == nil || pod.Status.Phase != core.PodPending || d.reason != reasonNode {
		return d
	}
	switch schedulingResource(d.detail) {
	case "CPU":
		d.reason = "not enough CPU on any node"
	case "memory":
		d.reason = "not enough memory on any node"
	}
	return d
}

func schedulingResource(message string) string {
	message = strings.ToLower(message)
	switch {
	case strings.Contains(message, "insufficient cpu"):
		return "CPU"
	case strings.Contains(message, "insufficient memory"):
		return "memory"
	default:
		return "node"
	}
}

func schedulingDeadlineDiagnosis(d diagnosis, n wf.NodeStatus, pod *core.Pod, stopped bool) diagnosis {
	if stopped || !terminalNode(n) || pod == nil || podStarted(pod) {
		return d
	}
	// Argo's workflow deadline can end an unscheduled Pod before kubelet has
	// a StartTime from which to enforce the Pod activeDeadlineSeconds.
	if pod.Status.Reason != "DeadlineExceeded" && n.Message != "Step exceeded its deadline" && n.Message != "timeout" {
		return d
	}
	scheduled := unschedulableCondition(pod)
	if scheduled == nil {
		return d
	}
	d.reason = "Timed out waiting for " + schedulingResource(scheduled.Message)
	d.class, d.detail, d.exit = stepmodel.FailureDeadline, scheduled.Message, nil
	d.fact = schedulingWaitFacts(n, pod, scheduled.Message)
	return d
}

func unschedulableCondition(pod *core.Pod) *core.PodCondition {
	var scheduled *core.PodCondition
	for i := range pod.Status.Conditions {
		if pod.Status.Conditions[i].Type == core.PodScheduled {
			scheduled = &pod.Status.Conditions[i]
		}
	}
	if scheduled == nil || scheduled.Status != core.ConditionFalse || scheduled.Reason != "Unschedulable" {
		return nil
	}
	return scheduled
}

func schedulingWaitFacts(n wf.NodeStatus, pod *core.Pod, message string) *stepmodel.NativeDiagnostic {
	fact := nativeDiagnostic(reasonNode, message, "pod")
	fact.Cause = "node_deadline"
	if !pod.CreationTimestamp.IsZero() && !n.FinishedAt.IsZero() && !n.FinishedAt.Before(&pod.CreationTimestamp) {
		fact.WaitSeconds = new(int64(n.FinishedAt.Sub(pod.CreationTimestamp.Time).Seconds()))
	}
	requests := resources.PodRequests(pod, resources.PodResourcesOptions{})
	if cpu, ok := requests[core.ResourceCPU]; ok {
		fact.CPURequest = cpu.String()
	}
	if memory, ok := requests[core.ResourceMemory]; ok {
		fact.MemoryRequest = memory.String()
	}
	return fact
}

func podStarted(pod *core.Pod) bool {
	if pod.Status.Phase == core.PodRunning || pod.Status.Phase == core.PodSucceeded {
		return true
	}
	for _, statuses := range [][]core.ContainerStatus{pod.Status.InitContainerStatuses, pod.Status.ContainerStatuses, pod.Status.EphemeralContainerStatuses} {
		for _, status := range statuses {
			if status.RestartCount > 0 || containerStarted(status.State) || containerStarted(status.LastTerminationState) {
				return true
			}
		}
	}
	return false
}

func containerStarted(state core.ContainerState) bool {
	return state.Running != nil || state.Terminated != nil && !state.Terminated.StartedAt.IsZero()
}

func resourceWaitFact(pod *core.Pod, reason string) *stepmodel.ResourceWaitFact {
	if pod == nil || pod.Status.Phase != core.PodPending || pod.CreationTimestamp.IsZero() || !stepmodel.ResourceWait(reason) {
		return nil
	}
	name := core.ResourceCPU
	if reason == "not enough memory on any node" {
		name = core.ResourceMemory
	}
	requests := resources.PodRequests(pod, resources.PodResourcesOptions{})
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
