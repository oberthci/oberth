package argojob

import (
	"context"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

func (e *Executor) recordedProbeEnd(ctx context.Context, attempt holdProbe, pod *core.Pod, terminated bool) bool {
	w, ok := e.config.Cache.Workflow(attempt.observation.workflow)
	if !ok || (attempt.workflow != nil && attempt.workflow.UID != w.UID) {
		return false
	}
	if terminated && w.Spec.Shutdown != "" {
		return true
	}
	if w.UID == "" || !controlledBy(w, pod) {
		return false
	}
	if terminated && attempt.observation.hold.Generation > 0 {
		return true
	}
	return probeTerminalEnd(attempt, w, pod, terminated) || e.recordedProbeAction(ctx, attempt, string(w.UID), terminated)
}

func probeTerminalEnd(attempt holdProbe, fresh *wf.Workflow, pod *core.Pod, terminated bool) bool {
	h := attempt.observation.hold
	// Use the discovery snapshot for compressed or offloaded nodes. The
	// informer may also have an inline receipt published during exec.
	return probeTerminalReceipt(attempt.workflow, pod, h, terminated) || probeTerminalReceipt(fresh, pod, h, terminated)
}

func probeTerminalReceipt(w *wf.Workflow, pod *core.Pod, h model.LiveHold, terminated bool) bool {
	if w == nil {
		return false
	}
	n := w.Status.Nodes[h.NodeID]
	if !n.Phase.Completed() || !holdBindingMatches(w, n, pod, h) {
		return false
	}
	var result model.LiveHold
	receipt := readHoldResult(w, n, pod, &result)
	if receipt == nil || h.Generation > 0 && result.Generation != h.Generation {
		return false
	}
	return terminated || result.State == "expired" || receipt.Outcome == "passed"
}

// All durable reads share the original probe deadline.
func (e *Executor) recordedProbeAction(ctx context.Context, attempt holdProbe, workflowUID string, terminated bool) bool {
	if e.config.Runs == nil || ctx.Err() != nil {
		return false
	}
	h := attempt.observation.hold
	r, err := e.config.Runs.Run(ctx, h.RunID)
	if err != nil || r.Origin.NativeUID() != workflowUID {
		return false
	}
	if r.Status == stepmodel.RunCancelled {
		return true
	}
	stopping, err := e.probeStopRequested(ctx, r.ID)
	if err != nil || stopping {
		return stopping
	}
	if h.Generation < 1 && !terminated {
		return false
	}
	// A live rerun has already consumed its resume intent.
	q := stateport.HoldEndQuery{
		RunID: r.ID, NodeID: h.NodeID, PodUID: h.PodUID, NativeUID: workflowUID,
		Generation: h.Generation, RestartCount: h.RestartCount, ReleaseOnly: attempt.observation.logRerunning,
	}
	recorded, err := e.config.Runs.HoldEndRecorded(ctx, q)
	return err == nil && recorded
}

func (e *Executor) probeStopRequested(ctx context.Context, id string) (bool, error) {
	obligations, err := e.config.Runs.Obligations(ctx, id)
	if err != nil {
		return false, err
	}
	for _, o := range obligations {
		if o.Kind == "stop" && (o.Value == stateport.ObligationStop || o.Value == stateport.ObligationTerminate) {
			return true, nil
		}
	}
	return false, nil
}
