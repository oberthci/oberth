package argojob

import (
	"fmt"
	"strings"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

// The wrapper receipt separates a completed command from the later hold ending.
func heldCommandDiagnosis(d diagnosis, in projectionInput, n wf.NodeStatus, pod *core.Pod) diagnosis {
	if !in.entry.HoldArmed || !terminalNode(n) || !holdArmed(in.w, n) {
		return d
	}
	result := nativeHoldResult(in.w, n, holdFailurePodUID(in, n, pod))
	if result == nil || result.OriginalExit < 1 || result.OriginalExit > 255 || result.Outcome == "passed" {
		return d
	}
	ending := holdEnding(in, n, pod, result.Reason)
	fact := stepmodel.FailureFact{Kind: "Hold", UID: result.PodUID, Reason: ending, ExitCode: new(int32(result.OriginalExit))}
	if !fact.IsHoldEnding() {
		fact.Reason = "interrupted"
	}
	d.reason, d.class, d.exit = fmt.Sprintf(reasonExit, result.OriginalExit), stepmodel.FailureAuthor, new(result.OriginalExit)
	d.detail = strings.TrimSpace(d.detail + "\nhold ended: " + fact.Reason)
	source := "node"
	if pod != nil {
		source = "pod"
	}
	// The validated receipt keeps its Pod identity even after Pod collection.
	d.fact = &stepmodel.NativeDiagnostic{Source: source, NativeUID: retainedUID(result.PodUID), FailureFacts: []stepmodel.FailureFact{fact}}
	return d
}

func holdFailurePodUID(in projectionInput, n wf.NodeStatus, pod *core.Pod) string {
	if pod != nil {
		if timingRestart(pod, "main") != 0 {
			return ""
		}
		return string(pod.UID)
	}
	for _, previous := range in.previousNodes {
		if previous.NodeID == n.ID && !previous.PodRestarted && !previous.PodReplaced {
			return previous.PodUID
		}
	}
	return ""
}

func holdEnding(in projectionInput, n wf.NodeStatus, pod *core.Pod, reason string) string {
	if pod != nil && pod.Status.Reason == "DeadlineExceeded" || n.Message == "Step exceeded its deadline" || n.Message == "timeout" {
		if in.w.Spec.ActiveDeadlineSeconds != nil && !in.w.Status.StartedAt.IsZero() {
			deadline := in.w.Status.StartedAt.Add(time.Duration(*in.w.Spec.ActiveDeadlineSeconds) * time.Second)
			if !n.FinishedAt.Time.Before(deadline) {
				return "workflow deadline"
			}
		}
		return "native deadline"
	}
	if stoppedNode(in, n) || reason == "context canceled" {
		return "cancelled"
	}
	return reason
}
