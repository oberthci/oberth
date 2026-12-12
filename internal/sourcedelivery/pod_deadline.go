package sourcedelivery

import (
	"net/http"
	"time"

	core "k8s.io/api/core/v1"
)

// SetPodTimingHeaders returns only the native facts read during authentication.
func SetPodTimingHeaders(header http.Header, pod *core.Pod) {
	if pod != nil && pod.Status.StartTime != nil && !pod.Status.StartTime.IsZero() {
		header.Set(PodStartTimeHeader, pod.Status.StartTime.Format(time.RFC3339Nano))
	}
	if deadline := PodDeadline(pod); !deadline.IsZero() {
		header.Set(PodDeadlineHeader, deadline.Format(time.RFC3339Nano))
	}
}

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
