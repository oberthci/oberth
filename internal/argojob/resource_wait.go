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
	d.reason = resourceWaitReason(schedulingResource(d.detail))
	return d
}

func schedulingResource(message string) string {
	message = strings.ToLower(message)
	switch {
	case strings.Contains(message, "insufficient cpu"):
		return "cpu"
	case strings.Contains(message, "insufficient memory"):
		return "memory"
	default:
		return "node"
	}
}

func schedulingDeadlineDiagnosis(d diagnosis, in projectionInput, n wf.NodeStatus, pod *core.Pod) diagnosis {
	if stoppedNode(in, n) || !terminalNode(n) || (n.Message != "Step exceeded its deadline" && n.Message != "timeout") {
		return d
	}
	fact, message := schedulingFact(in, n, pod)
	if fact == nil {
		if pod == nil && n.HostNodeName == "" && !previouslyRan(in, n) {
			d.reason, d.class = reasonDeadline, stepmodel.FailureDeadline
			d.fact = nativeDiagnostic(reasonDeadline, "", "node")
		}
		return d
	}
	name := fact.ResourceWait.Resource
	switch name {
	case "cpu":
		name = "CPU"
	case "node":
		name = "a node"
	}

	d.reason, d.class, d.exit = "Timed out waiting for "+name, stepmodel.FailureDeadline, nil
	fact.Cause = "node_deadline"
	fact.TransitionAt = timePointer(n.FinishedAt.Time)
	d.fact = fact
	d.detail = message
	return d
}

// Native start time includes scheduling; prior Running or terminal evidence
// excludes the fallback for an unobserved scheduling state.
func previouslyRan(in projectionInput, n wf.NodeStatus) bool {
	for _, old := range in.previous {
		if old.Path == in.paths[n.ID].name && latestNode(old.Attempts) == n.ID &&
			(old.Status == stepmodel.StepRunning || terminalStep(old.Status)) {
			return true
		}
	}
	return false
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
	if pod == nil || pod.Status.Phase != core.PodPending || pod.Spec.NodeName != "" || podStarted(pod) ||
		unschedulableCondition(pod) == nil || (reason != reasonNode && !stepmodel.ResourceWait(reason)) {
		return nil
	}
	name := core.ResourceName(schedulingResource(unschedulableCondition(pod).Message))
	requests := resources.PodRequests(pod, resources.PodResourcesOptions{})
	return &stepmodel.ResourceWaitFact{Since: pod.CreationTimestamp.UTC(), Resource: string(name), Request: resourceWaitValue(requests[name], name)}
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

func schedulingFact(in projectionInput, n wf.NodeStatus, pod *core.Pod) (*stepmodel.NativeDiagnostic, string) {
	if pod != nil {
		wait := resourceWaitFact(pod, reasonNode)
		if wait == nil {
			return nil, ""
		}
		fact := nativeDiagnostic(reasonNode, unschedulableCondition(pod).Message, "pod")
		fact.ResourceWait = wait
		return fact, unschedulableCondition(pod).Message
	}
	for _, old := range in.previous {
		if old.Path == in.paths[n.ID].name && latestNode(old.Attempts) == n.ID && retainedSchedulingFact(old) && old.Diagnostic.WorkflowUID == retainedUID(string(in.w.UID)) {
			return old.Diagnostic.Clone(), old.Detail
		}
	}
	return nil, ""
}

func retainedSchedulingFact(old stepmodel.RunStep) bool {
	d := old.Diagnostic
	return d != nil && d.Source == "pod" && d.ResourceWait != nil &&
		(old.Status == stepmodel.StepQueued && d.Cause == "node" || stepmodel.ResourceDeadline(old.DisplayReason) && d.Cause == "node_deadline")
}

func resourceWaitReason(resource string) string {
	switch resource {
	case "cpu":
		return "not enough CPU on any node"
	case "memory":
		return "not enough memory on any node"
	default:
		return reasonNode
	}
}

// A Pod deletion can precede the terminal Workflow update in the informer cache.
func retainedPendingScheduling(d diagnosis, in projectionInput, n wf.NodeStatus, pod *core.Pod) diagnosis {
	if pod != nil || n.Phase != wf.NodePending || stoppedNode(in, n) {
		return d
	}
	fact, message := schedulingFact(in, n, nil)
	if fact != nil && fact.Cause == "node" {
		d.fact, d.detail, d.reason = fact, message, resourceWaitReason(fact.ResourceWait.Resource)
	}
	return d
}
