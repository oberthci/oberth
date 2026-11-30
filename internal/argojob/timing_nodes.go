package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"slices"
)

func nodeTimingRelevant(value stepmodel.NativeTiming) bool {
	for _, attempt := range value.Attempts {
		if attempt.Evicted && attempt.AssignedNode != "" {
			return true
		}
	}
	return false
}

func (t *timingOwner) nodeObject(event argowatch.NativeObservation, node *core.Node) bool {
	if staleTimingObject(t.workflow, event) {
		return false
	}
	sequence := t.workflow.Sequence
	for path, value := range t.steps {
		if !slices.ContainsFunc(value.Attempts, func(a stepmodel.NativeAttemptTiming) bool {
			return a.Evicted && a.AssignedNode == node.Name && a.ControllerFinished != nil
		}) {
			continue
		}
		before := value
		value = value.Clone()
		for _, attempt := range value.Attempts {
			if !attempt.Evicted || attempt.AssignedNode != node.Name || attempt.ControllerFinished == nil {
				continue
			}
			native := wf.NodeStatus{FinishedAt: meta.NewTime(*attempt.ControllerFinished)}
			pod := &core.Pod{Spec: core.PodSpec{NodeName: attempt.AssignedNode}, Status: core.PodStatus{Reason: "Evicted", Phase: core.PodFailed, Message: evictionMessage(attempt.EvictionResource)}}
			d := pressureDiagnosis(diagnosis{reason: reasonEvicted}, native, pod, []*core.Node{node})
			t.cause(&value, event, timingCause{node: attempt.NodeID, cause: nativeCause(d.reason), pod: attempt.PodUID})
		}
		t.commitRow(path, before, value, event)
	}
	return t.workflow.Sequence != sequence
}

func evictionMessage(resource string) string {
	switch resource {
	case "memory_pressure":
		return "memory"
	case "disk_pressure":
		return "ephemeral-storage"
	case "pid_pressure":
		return "pid"
	}
	return ""
}

func (t *timingOwner) hasNodeTiming() bool {
	for _, value := range t.steps {
		if nodeTimingRelevant(value) {
			return true
		}
	}
	return false
}
