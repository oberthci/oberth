package argojob

import (
	core "k8s.io/api/core/v1"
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
