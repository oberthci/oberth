package argojob

import (
	"context"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func (e *Executor) reportEndedHold(ctx context.Context, pass *terminalHoldScan, n wf.NodeStatus, p *core.Pod) (bool, error) {
	t, w := pass.tracking, pass.workflow
	key := terminalHoldIdentity(n)
	h := model.LiveHold{HeldNotice: model.HeldNotice{RunID: t.binding.RunID, Step: nodePath(w, n), NodeID: n.ID},
		State: "unknown", NativeUID: t.binding.Workflow.UID, End: n.FinishedAt.Time}
	if t.terminalHoldChecks[key].lostReported {
		return false, e.reportMissingHold(ctx, pass, n, h)
	}
	if p == nil {
		if e.config.Pods == nil && !n.Fulfilled() {
			return false, nil
		}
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
	if !n.Fulfilled() && nativeHoldPodLoss(p) == "" {
		return false, nil
	}
	e.observeEndedPodHold(w, n, p, &h)
	return false, e.config.Reporter.HoldResult(ctx, h)
}

func (e *Executor) observeEndedPodHold(w *wf.Workflow, n wf.NodeStatus, p *core.Pod, h *model.LiveHold) {
	h.PodUID, h.PodName = string(p.UID), p.Name
	identity, _ := holdPodIdentity(p)
	h.RestartCount = identity.restart
	if !helperEndedHold(readHoldResult(w, n, p, h)) && mayLoseHold(w, n, p) {
		h.LossCause = nativeHoldPodLoss(p)
		if main := holdMainTermination(p); main != nil && !main.FinishedAt.IsZero() {
			h.End = main.FinishedAt.Time
		}
		if h.End.IsZero() {
			h.End = e.config.Now().UTC()
		}
	}
}

func (e *Executor) reportMissingHold(ctx context.Context, pass *terminalHoldScan, n wf.NodeStatus, h model.LiveHold) error {
	t, w := pass.tracking, pass.workflow
	h.PodUID, _ = holdFailurePod(projectionInput{previousNodes: t.previousNodes}, n, nil)
	if helperEndedHold(readHoldResult(w, n, nil, &h)) {
		return e.config.Reporter.HoldResult(ctx, h)
	}
	h.State = "lost"
	if e.config.Pods != nil && mayLoseHold(w, n, nil) {
		h.LossCause = stepmodel.HoldLossPodGone
		if h.End.IsZero() {
			h.End = e.config.Now().UTC()
		}
	} else {
		h.PodUID = ""
	}
	return e.reportLostHold(ctx, t, terminalHoldIdentity(n), h)
}

// The initial result records the authored exit as soon as the hold opens.
func helperEndedHold(r *holdTerminalResult) bool {
	return r != nil && (r.Outcome != "" || r.Reason != "")
}

func mayLoseHold(w *wf.Workflow, n wf.NodeStatus, p *core.Pod) bool {
	return n.Phase != wf.NodeSucceeded && (!w.Spec.Shutdown.Enabled() || heldRunEnd(w) == reasonHoldUnfixed) && !nativeShutdown(n.Message) &&
		!stepmodel.HoldExpiryReason(holdEnding(projectionInput{w: w}, n, p, ""))
}

func heldAttemptMissingFromCache(t *tracking, pods []*core.Pod) bool {
	for _, old := range t.previousNodes {
		if old.PodUID == "" || old.Status != stepmodel.StepRunning && old.Status != stepmodel.StepHeld {
			continue
		}
		if !slices.ContainsFunc(pods, func(p *core.Pod) bool { return p != nil && string(p.UID) == old.PodUID }) {
			return true
		}
	}
	return false
}

func hasHoldPodEvidence(p *core.Pod) bool {
	return heldPod(p) || nativeHoldPodLoss(p) != ""
}

func nativeHoldPodLoss(p *core.Pod) string {
	if p == nil {
		return ""
	}
	main := holdMainTermination(p)
	if main != nil && main.Reason == "OOMKilled" {
		return stepmodel.HoldLossOOM
	}
	switch p.Status.Reason {
	case "Evicted":
		return stepmodel.HoldLossEvicted
	case "NodeLost", "NodeShutdown":
		return stepmodel.HoldLossNodeGone
	}
	// An authored command can exit 137 without a kill signal.
	if main != nil && main.Signal == 9 {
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
