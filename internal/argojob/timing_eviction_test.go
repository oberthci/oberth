package argojob

import (
	"testing"

	core "k8s.io/api/core/v1"
)

func TestTimingPodPressureUsesSanitizedEviction(t *testing.T) {
	for _, tc := range []struct{ message, want string }{
		{"The node was low on resource: memory. ", "memory_pressure"},
		{"The node was low on resource: ephemeral-storage. ", "disk_pressure"},
		{"Pod was rejected: The node had condition: [PIDPressure]. ", "pid_pressure"},
		{"memory", ""},
		{"unrecognized memory detail", ""},
		{`Usage of EmptyDir volume "scratch" exceeds the limit "1Gi".`, ""},
	} {
		t.Run(tc.message, func(t *testing.T) {
			pod := &core.Pod{Status: core.PodStatus{Reason: "Evicted", Message: tc.message}}
			if got := podEvictionResource(pod); got != tc.want {
				t.Fatal("timing bypassed the typed eviction parser", got, tc.want)
			}
			pod.Status.Reason = "other"
			if got := podEvictionResource(pod); got != "" {
				t.Fatal("non-evicted Pod acquired pressure timing", got)
			}
		})
	}
}
