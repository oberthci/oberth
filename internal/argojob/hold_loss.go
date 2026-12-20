package argojob

import (
	"context"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

// Argo fulfils a node only after it collected the helper's final receipt, or
// gave up on it. An earlier look cannot tell a lost hold from one that ended.
func (e *Executor) reportEndedHold(ctx context.Context, pass *terminalHoldScan, n wf.NodeStatus, p *core.Pod) (bool, error) {
	t, w := pass.tracking, pass.workflow
	key := terminalHoldIdentity(n)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: t.binding.RunID, Step: nodePath(w, n), NodeID: n.ID},
		State: "unknown", NativeUID: t.binding.Workflow.UID, End: n.FinishedAt.Time}
	if t.terminalHoldChecks[key].lostReported {
		return false, e.reportMissingHold(ctx, pass, n, h)
	}
	if p == nil {
		var deferred bool
		var err error
		p, deferred, err = e.terminalHoldPod(ctx, pass, n)
		if deferred || err != nil {
			return deferred, err
		}
	}
	if p == nil {
		return false, e.reportMissingHold(ctx, pass, n, h)
	}
	observeEndedPodHold(pass, n, p, &h)
	explainLostHold(pass.steps, h)
	return false, e.config.Reporter.HoldResult(ctx, h)
}

func observeEndedPodHold(pass *terminalHoldScan, n wf.NodeStatus, p *core.Pod, h *model.LiveHold) {
	h.PodUID, h.PodName = string(p.UID), p.Name
	identity, _ := holdPodIdentity(p)
	h.RestartCount = identity.restart
	w := pass.workflow
	if r := readHoldResult(w, n, p, h); !helperEndedHold(r) && mayLoseHold(w, n, p) {
		h.LossCause = nativeHoldPodLoss(p, r != nil)
		_, h.LastExit = holdFailurePod(projectionInput{previousNodes: pass.tracking.previousNodes}, n, p)
		keepLossExit(h, r)
		if main := holdMainTermination(p); main != nil && !main.FinishedAt.IsZero() {
			h.End = main.FinishedAt.Time
		}
	}
}

func (e *Executor) reportMissingHold(ctx context.Context, pass *terminalHoldScan, n wf.NodeStatus, h model.LiveHold) error {
	t, w := pass.tracking, pass.workflow
	h.PodUID, h.LastExit = holdFailurePod(projectionInput{previousNodes: t.previousNodes}, n, nil)
	result := readHoldResult(w, n, nil, &h)
	if helperEndedHold(result) {
		return e.config.Reporter.HoldResult(ctx, h)
	}
	h.State = "lost"
	if e.config.Pods != nil && mayLoseHold(w, n, nil) {
		h.LossCause = stepmodel.HoldLossPodGone
		keepLossExit(&h, result)
		explainLostHold(pass.steps, h)
	} else {
		h.PodUID = ""
	}
	return e.reportLostHold(ctx, t, terminalHoldIdentity(n), h)
}

func keepLossExit(h *model.LiveHold, receipt *holdTerminalResult) {
	if h.LastExit == nil && receipt != nil && receipt.OriginalExit > 0 && receipt.OriginalExit <= 255 {
		h.LastExit = new(receipt.OriginalExit)
	}
}

// Refine the opened hold's evidence only when the settled native loss is bound
// to the same physical Pod. The step's recorded command exit is left intact.
func explainLostHold(steps []stepmodel.RunStep, h model.LiveHold) {
	if h.LossCause == "" || h.PodUID == "" {
		return
	}
	for i := range steps {
		step := &steps[i]
		if step.Path != h.Step || latestNode(step.Attempts) != h.NodeID || step.Diagnostic == nil {
			continue
		}
		refineHoldLossFact(step, h.PodUID, h.LossCause)
		return
	}
}

func refineHoldLossFact(step *stepmodel.RunStep, podUID, cause string) {
	facts := step.Diagnostic.FailureFacts
	for _, fact := range facts {
		if fact.Kind == "Hold" && fact.UID == podUID && stepmodel.HoldLossReason(fact.Reason) {
			cause = fact.Reason
			break
		}
	}
	evidence := failureEvidence{facts: facts[:0]}
	for _, fact := range facts {
		if fact.Kind == "Hold" && fact.UID == podUID && fact.Reason == "interrupted" {
			fact.Reason = cause
			step.Detail = strings.ReplaceAll(step.Detail, "hold ended: interrupted", "hold ended: "+stepmodel.HoldLossDetail(cause))
		}
		evidence.fact(fact)
	}
	step.Diagnostic.FailureFacts = evidence.facts
}

// The initial result records the authored exit as soon as the hold opens. A
// signal names no end of the helper's own: deleting, evicting or draining the
// Pod sends one before the kill, and the helper still has time to save it.
func helperEndedHold(r *holdTerminalResult) bool {
	return r != nil && (r.Outcome != "" || r.Reason != "" && !strings.HasPrefix(r.Reason, holdSignalReason))
}

func mayLoseHold(w *wf.Workflow, n wf.NodeStatus, p *core.Pod) bool {
	return n.Phase != wf.NodeSucceeded && (!w.Spec.Shutdown.Enabled() || heldRunEnd(w) == reasonHoldUnfixed) && !nativeShutdown(n.Message) &&
		!stepmodel.HoldExpiryReason(holdEnding(projectionInput{w: w}, n, p, ""))
}

func nativeHoldPodLoss(p *core.Pod, openReceipt bool) string {
	main := holdMainTermination(p)
	killed := main != nil && main.ExitCode == 137
	// The runtime reports this reason for any earlier memory event as well. Only
	// the kill itself leaves 137; a helper that ended its hold leaves its exit.
	if killed && main.Reason == "OOMKilled" {
		return stepmodel.HoldLossOOM
	}
	switch p.Status.Reason {
	case "Evicted":
		return stepmodel.HoldLossEvicted
	case "NodeLost", "NodeShutdown", "Terminated":
		// The kubelet writes "Terminated" when it drains its node for a shutdown.
		return stepmodel.HoldLossNodeGone
	}
	if p.DeletionTimestamp != nil {
		return stepmodel.HoldLossPodGone
	}
	// An authored command can exit 137 too. Only a receipt the helper never
	// finished shows that the kill took the hold.
	if killed && openReceipt {
		return stepmodel.HoldLossKilled
	}
	return ""
}

func holdMainTermination(p *core.Pod) *core.ContainerStateTerminated {
	for _, c := range p.Status.ContainerStatuses {
		if c.Name == "main" {
			return c.State.Terminated
		}
	}
	return nil
}
