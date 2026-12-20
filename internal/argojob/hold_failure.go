package argojob

import (
	"cmp"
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
	uid, recordedExit := holdFailurePod(in, n, pod)
	result := nativeHoldResult(in.w, n, uid)
	if result == nil || result.OriginalExit < 1 || result.OriginalExit > 255 || result.Outcome == "passed" {
		return d
	}
	ending := holdEnding(in, n, pod, result.Reason)
	fact := stepmodel.FailureFact{Kind: "Hold", UID: result.PodUID, Reason: ending, ExitCode: new(int32(result.OriginalExit))}
	if !fact.IsHoldEnding() {
		fact.Reason = cmp.Or(recordedHoldLoss(in.previous, n.ID, fact.UID), "interrupted")
	}
	// Retain the exit already recorded for this physical Pod. A command receipt
	// supplies diagnostic facts, never a replacement for recorded evidence.
	d.exit = cmp.Or(recordedExit, d.exit)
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

// The receipt never names a loss. Keep the one an earlier look confirmed.
func recordedHoldLoss(previous []stepmodel.RunStep, node, uid string) string {
	for _, step := range previous {
		if latestNode(step.Attempts) != node || step.Diagnostic == nil {
			continue
		}
		for _, fact := range step.Diagnostic.FailureFacts {
			if fact.Kind == "Hold" && fact.UID == uid && stepmodel.HoldLossReason(fact.Reason) {
				return fact.Reason
			}
		}
	}
	return ""
}

func heldOriginalDiagnosis(d diagnosis, exit int) diagnosis {
	if d.class == stepmodel.FailureDeadline || (d.class != stepmodel.FailureInfrastructure || d.reason == reasonBeforeStart) && d.fact == nil && failureCause(d.reason) == "" {
		d.reason, d.class = fmt.Sprintf(reasonExit, exit), stepmodel.FailureAuthor
		d.fact = nil
	}
	return d
}

// keepHeldCommandExit keeps the held command's own exit as the reason when the
// container later ends OOMKilled: that kill came after the command exited, so it
// stays failure evidence (the oom cause and the Pod fact), not the outcome. An
// original exit of 137 is the command killed by that OOM, which stays the reason.
func keepHeldCommandExit(step *stepmodel.RunStep, in projectionInput) {
	if step.DisplayReason != reasonOOM {
		return
	}
	fact := heldCommandFact(*step, in.previous)
	if fact == nil || fact.ExitCode == nil || *fact.ExitCode == 137 {
		return
	}
	// A saved receipt needs the same binding as a fresh one. Without a
	// Pod or a new receipt, leave the last merged diagnosis intact.
	n := in.w.Status.Nodes[latestNode(step.Attempts)]
	pod := boundPod(in.w, n, in.pods)
	uid, _ := holdFailurePod(in, n, pod)
	if uid != fact.UID || n.FailedPodRestarts > 0 || pod == nil && nativeHoldResult(in.w, n, uid) == nil {
		return
	}
	step.DisplayReason = heldOriginalDiagnosis(diagnosis{}, int(*fact.ExitCode)).reason
}

func heldFailureDetail(detail string, fact stepmodel.FailureFact) string {
	if fact.ExitCode == nil {
		return detail
	}
	suffix := fmt.Sprintf("command exited with code %d\nhold ended: %s", *fact.ExitCode, stepmodel.HoldLossDetail(fact.Reason))
	if strings.Contains(detail, suffix) {
		return detail
	}
	return strings.TrimSpace(detail + "\n" + suffix)
}

func holdFailurePod(in projectionInput, n wf.NodeStatus, pod *core.Pod) (string, *int) {
	uid := ""
	if pod != nil {
		if timingRestart(pod, "main") != 0 {
			return "", nil
		}
		uid = string(pod.UID)
	}
	for _, previous := range in.previousNodes {
		if previous.NodeID != n.ID || previous.PodRestarted || previous.PodReplaced {
			continue
		}
		if pod == nil || uid == previous.PodUID {
			return previous.PodUID, previous.Exit
		}
	}
	return uid, nil
}

func holdEnding(in projectionInput, n wf.NodeStatus, pod *core.Pod, reason string) string {
	if stepmodel.HoldExpiryReason(reason) {
		return reason
	}
	if workflowHoldDeadline(in.w, n) {
		return "native deadline"
	}
	if pod != nil && pod.Status.Reason == "DeadlineExceeded" || n.Message == "Step exceeded its deadline" || n.Message == "timeout" {
		return "native deadline"
	}
	if stoppedNode(in, n) || reason == "context canceled" {
		return "cancelled"
	}
	return reason
}

func workflowHoldDeadline(w *wf.Workflow, n wf.NodeStatus) bool {
	if w.Spec.ActiveDeadlineSeconds == nil || w.Status.StartedAt.IsZero() || n.FinishedAt.IsZero() {
		return false
	}
	deadline := w.Status.StartedAt.Add(time.Duration(*w.Spec.ActiveDeadlineSeconds) * time.Second)
	return !n.FinishedAt.Time.Before(deadline) && strings.Contains(w.Status.Message, "deadline")
}
