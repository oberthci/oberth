package argojob

import (
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
)

// PodScheduled carries the scheduler's FailedScheduling diagnosis. Keep its full
// message in detail and replace only the generic current waiting reason.
func resourceDiagnosis(d diagnosis, pod *core.Pod, snapshot argowatch.ResourceCapacity) diagnosis {
	if pod == nil || pod.Status.Phase != core.PodPending || d.reason != reasonNode {
		return d
	}
	if reason := snapshot.Waiting(pod, d.detail); reason != "" {
		d.reason = reason
	}
	return d
}
