package argojob

import (
	"cmp"
	"reflect"
	"slices"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

// Independently watched Pods can disappear before their admitted path resolves.
// Keep only compact facts, sharing the run's key and per-receipt byte budgets.
type pendingPodTiming struct {
	value stepmodel.NativeTiming
	event argowatch.NativeObservation
}

func (t *timingOwner) retainPendingPod(event argowatch.NativeObservation, pod *core.Pod) {
	uid := string(pod.UID)
	if !pendingPodIdentity(pod) {
		return
	}
	old, exists := t.pendingPods[uid]
	if !exists && len(t.steps)+len(t.pendingPods) >= stateport.NativeTimingKeys {
		t.workflow.Omitted.Attempts++
		t.touchWorkflow(event)
		return
	}
	if exists && !samePendingPod(old, pod) {
		return
	}
	seed := old.value
	if !exists {
		seed.WorkflowUID, seed.Process = t.binding.Workflow.UID, t.workflow.Process
	}
	value := compactPendingPod(seed, event, pod, uid)
	if len(value.Attempts) != 1 || value.Attempts[0].NodeID == "" {
		t.workflow.Omitted.Attempts++
		t.touchWorkflow(event)
		return
	}
	event.Object = nil
	if t.pendingPods == nil {
		t.pendingPods = map[string]pendingPodTiming{}
	}
	t.pendingPods[uid] = pendingPodTiming{value: value, event: event}
	if !reflect.DeepEqual(old.value, value) {
		t.touchWorkflow(event)
	}
}

func pendingPodIdentity(pod *core.Pod) bool {
	return pod.UID != "" && pod.Annotations["workflows.argoproj.io/node-id"] != "" && pod.Annotations["workflows.argoproj.io/node-name"] != ""
}

func samePendingPod(old pendingPodTiming, pod *core.Pod) bool {
	a := old.value.Attempts[0]
	return a.NodeID == pod.Annotations["workflows.argoproj.io/node-id"] && a.NodeName == pod.Annotations["workflows.argoproj.io/node-name"]
}

func compactPendingPod(old stepmodel.NativeTiming, event argowatch.NativeObservation, pod *core.Pod, uid string) stepmodel.NativeTiming {
	value := old.Clone()
	if len(value.Attempts) == 0 {
		value = stepmodel.NativeTiming{WorkflowUID: old.WorkflowUID, Process: old.Process, Incomplete: true,
			Attempts: []stepmodel.NativeAttemptTiming{{NodeID: pod.Annotations["workflows.argoproj.io/node-id"], NodeName: pod.Annotations["workflows.argoproj.io/node-name"]}}}
	}
	a := &value.Attempts[0]
	for _, status := range pod.Status.ContainerStatuses {
		if !slices.ContainsFunc(a.Containers, func(c stepmodel.NativeContainerTiming) bool { return c.Name == status.Name }) {
			a.Containers = append(a.Containers, stepmodel.NativeContainerTiming{Name: status.Name})
		}
	}
	timingPodMilestones(a, pod)
	value = timingHealth(value, event, true)
	value.Cutoff = new(event.At)
	value = stateport.BoundNativeTiming(value, uid)
	return value
}

func (t *timingOwner) takePendingPods(id, name string) []pendingPodTiming {
	var pending []pendingPodTiming
	for uid, p := range t.pendingPods {
		if a := p.value.Attempts[0]; a.NodeID == id && a.NodeName == name {
			pending = append(pending, p)
			delete(t.pendingPods, uid)
		}
	}
	slices.SortFunc(pending, func(a, b pendingPodTiming) int {
		if order := cmp.Compare(a.event.Sequence, b.event.Sequence); order != 0 {
			return order
		}
		return cmp.Compare(a.value.Attempts[0].PodUID, b.value.Attempts[0].PodUID)
	})
	return pending
}

func bindPendingPods(value stepmodel.NativeTiming, index int, pending []pendingPodTiming) stepmodel.NativeTiming {
	for _, p := range pending {
		a := p.value.Attempts[0]
		// Container names are admitted by the Workflow template, never the Pod.
		a.Containers = slices.DeleteFunc(a.Containers, func(c stepmodel.NativeContainerTiming) bool {
			return !slices.ContainsFunc(value.Attempts[index].Containers, func(known stepmodel.NativeContainerTiming) bool { return known.Name == c.Name })
		})
		if value.Attempts[index].PodUID == "" {
			value.Attempts[index].PodUID = a.PodUID
			value.Attempts[index].PodName = a.PodName
			value.Attempts[index].AssignedNode = a.AssignedNode
			value.Attempts[index].Evicted = a.Evicted
			value.Attempts[index].EvictionResource = a.EvictionResource
		}
		value.Attempts = mergeTimingAttempts(value.Attempts, []stepmodel.NativeAttemptTiming{a})
		facts := p.value.Clone()
		facts.Attempts = nil
		value = mergeTimingRecovery(facts, value)
	}
	return value
}
