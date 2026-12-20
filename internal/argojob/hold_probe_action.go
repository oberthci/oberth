package argojob

import (
	"context"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

type probeMainEnd struct {
	pod        *core.Pod
	terminated bool
	kind       holdProbeFailureKind
}

func (e *Executor) recordedProbeEnd(ctx context.Context, attempt holdProbe, main probeMainEnd) probeEndEvidence {
	w, ok := e.config.Cache.Workflow(attempt.observation.workflow)
	if !ok || (attempt.graph.workflow != nil && attempt.graph.workflow.UID != w.UID) {
		return probeEndUnknown
	}
	if main.terminated && w.Spec.Shutdown != "" {
		return probeEndConfirmed
	}
	if w.UID == "" || !controlledBy(w, main.pod) {
		return probeEndUnknown
	}
	return e.boundProbeEnd(ctx, attempt, w, main)
}

func (e *Executor) boundProbeEnd(ctx context.Context, attempt holdProbe, w *wf.Workflow, main probeMainEnd) probeEndEvidence {
	h := attempt.observation.hold
	if main.terminated && h.Generation > 0 || probeTerminalEnd(attempt, w, main.pod, main.terminated) {
		return probeEndConfirmed
	}
	// A cold deadline with a Running or missing Pod needs a terminal receipt.
	if main.kind == holdProbeDeadline && !main.terminated && h.Generation == 0 {
		return probeEndUnknown
	}
	if e.recordedProbeAction(ctx, attempt, string(w.UID), main.terminated) {
		return probeEndConfirmed
	}
	if main.kind == holdProbeDeadline && attempt.observation.logRerunning && attempt.graph.storage.changedIn(w) {
		return probeEndGraphChanged
	}
	return probeEndUnknown
}

// Leave the newly published graph for the next discovery to expand.
func (s holdNodeStorage) changedIn(w *wf.Workflow) bool {
	fresh := workflowNodeStorage(w)
	return len(w.Status.Nodes) == 0 && fresh != (holdNodeStorage{}) && fresh != s
}

func probeTerminalEnd(attempt holdProbe, fresh *wf.Workflow, pod *core.Pod, terminated bool) bool {
	h := attempt.observation.hold
	// Use the discovery snapshot for compressed or offloaded nodes. The
	// informer may also have an inline receipt published during exec.
	return probeTerminalReceipt(attempt.graph.workflow, pod, h, terminated) || probeTerminalReceipt(fresh, pod, h, terminated)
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
	// An observed rerun needs a completion to corroborate its resume intent.
	q := stateport.HoldEndQuery{
		RunID: r.ID, NodeID: h.NodeID, PodUID: h.PodUID, NativeUID: workflowUID,
		Generation: h.Generation, RestartCount: h.RestartCount, ResumeObserved: attempt.observation.logRerunning,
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
