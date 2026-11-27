package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"slices"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func (t *timingOwner) podObject(event argowatch.NativeObservation, pod *core.Pod) {
	matched := false
	for path, value := range t.steps {
		index := slices.IndexFunc(value.Attempts, func(a stepmodel.NativeAttemptTiming) bool {
			return a.NodeID == pod.Annotations["workflows.argoproj.io/node-id"] && a.NodeName == pod.Annotations["workflows.argoproj.io/node-name"]
		})
		if index < 0 || pod.UID == "" {
			continue
		}
		matched = true
		before := value.Clone()
		value = value.Clone()
		index = timingPodAttempt(&value, index, pod)
		attempt := &value.Attempts[index]
		timingPodMilestones(attempt, pod)
		if !attempt.Evicted {
			closePodPressure(&value, string(pod.UID))
		}

		d := diagnosis{}
		_ = diagnosePod(&d, pod, timingTemplate(*attempt))
		t.cause(&value, event, timingCause{node: attempt.NodeID, container: d.container, restart: timingRestart(pod, d.container), cause: nativeCause(d.reason), pod: string(pod.UID), message: d.detail})
		t.commitRow(path, before, value, event)
	}
	if !matched {
		t.retainPendingPod(event, pod)
	}
}

func timingTemplate(attempt stepmodel.NativeAttemptTiming) *wf.Template {
	template := &wf.Template{ContainerSet: &wf.ContainerSetTemplate{}}
	for _, container := range attempt.Containers {
		if !template.IsMainContainerName(container.Name) {
			template.ContainerSet.Containers = append(template.ContainerSet.Containers, wf.ContainerNode{Container: core.Container{Name: container.Name}})
		}
	}
	return template
}

func timingRestart(pod *core.Pod, name string) int32 {
	for _, c := range pod.Status.ContainerStatuses {
		if c.Name == name {
			return c.RestartCount
		}
	}
	return 0
}

func podEvictionResource(pod *core.Pod) string {
	if pod.Status.Reason != "Evicted" {
		return ""
	}
	for _, condition := range []core.NodeConditionType{core.NodeMemoryPressure, core.NodeDiskPressure, core.NodePIDPressure} {
		if reason := relevantPressure(condition, pod.Status.Message); reason != "" {
			return pressureCause(reason)
		}
	}
	return ""
}

func timingPodAttempt(value *stepmodel.NativeTiming, index int, pod *core.Pod) int {
	for i := range value.Attempts {
		if value.Attempts[i].PodUID == string(pod.UID) {
			return i
		}
	}
	if value.Attempts[index].PodUID == "" {
		return index
	}
	old := value.Attempts[index]
	// A replacement never borrows a previous Pod's native endpoints.
	a := stepmodel.NativeAttemptTiming{NodeID: old.NodeID, NodeName: old.NodeName, ControllerStarted: old.ControllerStarted, ControllerFinished: old.ControllerFinished}
	for _, c := range old.Containers {
		if !slices.ContainsFunc(a.Containers, func(kept stepmodel.NativeContainerTiming) bool { return kept.Name == c.Name }) {
			a.Containers = append(a.Containers, stepmodel.NativeContainerTiming{Name: c.Name})
		}
	}
	value.Attempts = append(value.Attempts, a)
	return len(value.Attempts) - 1
}

func timingContainer(attempt *stepmodel.NativeAttemptTiming, status core.ContainerStatus) {
	if !slices.ContainsFunc(attempt.Containers, func(c stepmodel.NativeContainerTiming) bool { return c.Name == status.Name }) {
		return
	}
	if status.RestartCount > 0 {
		timingContainerState(attempt, status.Name, status.RestartCount-1, status.LastTerminationState)
	}
	timingContainerState(attempt, status.Name, status.RestartCount, status.State)
}

func timingContainerState(attempt *stepmodel.NativeAttemptTiming, name string, restart int32, state core.ContainerState) {
	index := slices.IndexFunc(attempt.Containers, func(c stepmodel.NativeContainerTiming) bool { return c.Name == name && c.Restart == restart })
	if index < 0 {
		attempt.Containers = append(attempt.Containers, stepmodel.NativeContainerTiming{Name: name, Restart: restart})
		index = len(attempt.Containers) - 1
	}
	c := &attempt.Containers[index]
	if state.Running != nil {
		c.Started = retainedTimingEndpoint(c.Started, timePointer(state.Running.StartedAt.Time))
	}
	if state.Terminated != nil {
		c.Started = retainedTimingEndpoint(c.Started, timePointer(state.Terminated.StartedAt.Time))
		c.Finished = retainedTimingEndpoint(c.Finished, timePointer(state.Terminated.FinishedAt.Time))
	}
	c.Inconsistent = c.Started != nil && c.Finished != nil && c.Finished.Before(*c.Started)
	// Native container timestamps never prove wrapper command endpoints.
}

func timingPodMilestones(attempt *stepmodel.NativeAttemptTiming, pod *core.Pod) {
	attempt.PodName, attempt.PodUID = pod.Name, string(pod.UID)
	attempt.AssignedNode, attempt.Evicted = pod.Spec.NodeName, pod.Status.Reason == "Evicted"
	attempt.EvictionResource = podEvictionResource(pod)
	attempt.PodCreated = retainedTimingEndpoint(attempt.PodCreated, timePointer(pod.CreationTimestamp.Time))
	if attempt.QueuedObserved == nil && attempt.PodCreated != nil {
		attempt.QueuedObserved, attempt.QueuedSource = new(*attempt.PodCreated), "pod_created_fallback"
	}
	for _, condition := range pod.Status.Conditions {
		if condition.Type == core.PodScheduled && condition.Status == core.ConditionTrue {
			attempt.PodScheduled = retainedTimingEndpoint(attempt.PodScheduled, timePointer(condition.LastTransitionTime.Time))
		}
	}
	for _, status := range pod.Status.ContainerStatuses {
		timingContainer(attempt, status)
	}
	attempt.Inconsistent = attempt.Inconsistent || reversedTiming(attempt.PodCreated, attempt.PodScheduled)

}

func closePodPressure(value *stepmodel.NativeTiming, uid string) {
	for i := range value.Causes {
		if value.Causes[i].Source == "node" && value.Causes[i].PodUID == uid {
			value.Causes[i].Open = false
		}
	}
}
