package sourcedelivery

import (
	"time"

	core "k8s.io/api/core/v1"
)

// PodDeadline uses the live Pod facts already read during authentication.
func PodDeadline(pod *core.Pod) time.Time {
	if pod == nil || pod.Status.StartTime == nil || pod.Status.StartTime.IsZero() || pod.Spec.ActiveDeadlineSeconds == nil {
		return time.Time{}
	}
	seconds := *pod.Spec.ActiveDeadlineSeconds
	if seconds < 0 || seconds > int64((1<<63-1)/time.Second) {
		return time.Time{}
	}
	return pod.Status.StartTime.Add(time.Duration(seconds) * time.Second)
}
