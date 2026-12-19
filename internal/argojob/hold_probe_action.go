package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

// A workflow stop, hold action or expiry can precede the Pod status update.
// All reads share the probe's deadline; unreadable records do not imply an action.
func (e *Executor) recordedProbeEnd(ctx context.Context, candidate holdObservation, pod *core.Pod) bool {
	if e.config.Runs == nil {
		return false
	}
	w, ok := e.config.Cache.Workflow(candidate.workflow)
	if !ok || w.UID == "" {
		return false
	}
	h := candidate.hold
	if n := w.Status.Nodes[h.NodeID]; terminalNode(n) && holdBindingMatches(w, n, pod, h) {
		var result model.LiveHold
		readHoldResult(w, n, pod, &result)
		if result.State == "expired" && result.Generation == h.Generation {
			return true
		}
	}
	return ctx.Err() == nil && e.recordedProbeAction(ctx, h, string(w.UID))
}

func (e *Executor) recordedProbeAction(ctx context.Context, h model.LiveHold, workflowUID string) bool {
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
	if h.Generation < 1 {
		return false
	}
	q := stateport.HoldAction{RunID: r.ID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: workflowUID, Generation: h.Generation, RestartCount: h.RestartCount}}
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
