package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// Only an action on this workflow and helper attempt explains a still-Running main.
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
	q := stateport.HoldAction{RunID: r.ID, NodeID: h.NodeID, PodUID: h.PodUID, Cycle: &stateport.AssistCycleChange{NativeUID: string(w.UID), Generation: h.Generation}}
	release, err := e.config.Runs.HoldRelease(ctx, q)
	if err == nil && (release == "pending" || release == "released") {
		return true
	}
	return e.recordedProbeCycleEnd(ctx, q)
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

func (e *Executor) recordedProbeCycleEnd(ctx context.Context, q stateport.HoldAction) bool {
	// Unreadable replies carry no generation; the existing open cycle identifies it.
	if q.Cycle.Generation < 1 {
		cycle, err := e.config.Runs.OpenAssistCycle(ctx, q.RunID, q.NodeID)
		if err != nil || cycle.PodUID != q.PodUID || cycle.NativeUID != q.Cycle.NativeUID || cycle.Generation < 1 {
			return false
		}
		q.Cycle.Generation = cycle.Generation
	}
	cycle, err := e.config.Runs.AssistCycle(ctx, q)
	if err == nil && cycle.NativeUID == q.Cycle.NativeUID && cycle.Outcome == "canceled" {
		return true
	}
	resumed, err := e.config.Runs.HoldResumed(ctx, q)
	return err == nil && resumed
}
