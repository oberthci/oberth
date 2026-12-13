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
	// The command's exit precedes the container's exit. Only native termination
	// evidence belongs in d.exit; a receipt arriving first must not preempt it.
	d = heldOriginalDiagnosis(d, result.OriginalExit)
	source := "node"
	if pod != nil {
		source = "pod"
	}
	// The validated receipt keeps its Pod identity even after Pod collection.
	if d.fact == nil {
		d.fact = nativeDiagnostic(d.reason, d.detail, source)
		d.fact.NativeUID = retainedUID(result.PodUID)
	}
	d.detail = heldFailureDetail(d.detail, fact)
	d.fact.FailureFacts = append(d.fact.FailureFacts, fact)
	return d
}

func heldOriginalDiagnosis(d diagnosis, exit int) diagnosis {
	if d.class == stepmodel.FailureDeadline || d.fact == nil && failureCause(d.reason) == "" {
		d.reason, d.class = fmt.Sprintf(reasonExit, exit), stepmodel.FailureAuthor
		d.fact = nil
	}
	return d
}

func heldFailureDetail(detail string, fact stepmodel.FailureFact) string {
	if fact.ExitCode == nil {
		return detail
	}
	suffix := fmt.Sprintf("command exited with code %d\nhold ended: %s", *fact.ExitCode, fact.Reason)
	if strings.Contains(detail, suffix) {
		return detail
	}
	return strings.TrimSpace(detail + "\n" + suffix)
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
