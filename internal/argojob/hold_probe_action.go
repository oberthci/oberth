package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// A workflow stop or an action on this helper attempt explains a still-Running main.
// All reads share the probe's deadline; unreadable records do not imply an action.
func (e *Executor) recordedProbeEnd(ctx context.Context, candidate holdObservation) bool {
	if e.config.Runs == nil {
		return false
	}
	w, ok := e.config.Cache.Workflow(candidate.workflow)
	if !ok || w.UID == "" {
		return false
	}
	h := candidate.hold
	r, err := e.config.Runs.Run(ctx, h.RunID)
	if err != nil || r.Origin.NativeUID() != string(w.UID) {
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
	q := stateport.HoldAction{RunID: r.ID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: string(w.UID), Generation: h.Generation, RestartCount: h.RestartCount}}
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
