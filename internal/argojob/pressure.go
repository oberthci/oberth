package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

// Pressure describes an affected assigned Pod, never spare capacity. A healthy
// executing Pod does not inherit its Node's pressure.
func pressureDiagnosis(d diagnosis, native wf.NodeStatus, pod *core.Pod, nodes []*core.Node) diagnosis {
	if pod == nil || !assignedEvictedPod(pod) {
		return d
	}
	for _, node := range nodes {
		if node.Name != pod.Spec.NodeName || retainedUID(string(node.UID)) == "" {
			continue
		}
		for _, condition := range node.Status.Conditions {
			if !pressureAtFailure(native, condition) {
				continue
			}
			if reason := relevantPressure(condition.Type, d.reason); reason != "" {
				d.reason = reason
				d.class = stepmodel.FailureInfrastructure
				d.fact = &stepmodel.NativeDiagnostic{Cause: pressureCause(reason), Source: "node", NativeUID: string(node.UID), TransitionAt: new(condition.LastTransitionTime.Time)}
				return d
			}
		}
	}
	return d
}

func pressureAtFailure(native wf.NodeStatus, condition core.NodeCondition) bool {
	return condition.Status == core.ConditionTrue && !condition.LastTransitionTime.IsZero() &&
		!native.FinishedAt.IsZero() && !condition.LastTransitionTime.After(native.FinishedAt.Time)
}

func relevantPressure(condition core.NodeConditionType, reason string) string {
	switch condition {
	case core.NodeDiskPressure:
		if reason == reasonDiskPressure {
			return reasonDiskPressure
		}
	case core.NodeMemoryPressure:
		if reason == reasonMemoryPressure {
			return reasonMemoryPressure
		}
	case core.NodePIDPressure:
		if reason == reasonPIDPressure {
			return reasonPIDPressure
		}
	}
	return ""
}

func assignedEvictedPod(pod *core.Pod) bool {
	return pod.Spec.NodeName != "" && pod.Status.Reason == "Evicted"
}
