package argojob

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

// A held run pauses (#2618). The native observer is the one owner of the hold
// pause: while a failed step of an assisted run is held, an agent listens and
// the server would accept the step's resume, spec.suspend keeps new steps from
// starting and the steps already running finish. When every paused hold has
// passed the run goes on. When one ended without a fix, the run ends through
// the stop path once nothing runs any more: exit handlers still run, and the
// run fails with the hold end's words.
//
// The hold pause annotation names the paused held nodes. The upstream retry
// of a step-only resume owns spec.suspend too; each owner removes only its own
// annotation and suspend returns to the admitted value only when neither is left.
const (
	holdPauseAnnotation = "oberth.ci/hold-pause"
	holdEndAnnotation   = "oberth.ci/hold-end"
	maxPausedHolds      = 64
)

// HoldListeners answers whether an agent waits for a run's holds now. Without
// one no hold pauses its run.
type HoldListeners interface {
	HoldListened(context.Context, string) (bool, error)
}

type pauseStep int

const (
	pauseKeep pauseStep = iota
	pauseLift
	pauseEnd
)

// heldPass is what one observer pass saw of a run's holds and Pods.
type heldPass struct {
	holds []model.LiveHold
	pods  []*core.Pod
}

func (e *Executor) steerHoldPause(ctx context.Context, t *tracking, w *wf.Workflow, seen heldPass) error {
	if t.child != nil || terminalWorkflow(w) || w.DeletionTimestamp != nil || w.Spec.Shutdown != "" {
		return nil
	}
	if w.Status.OffloadNodeStatusVersion != "" && len(w.Status.Nodes) == 0 {
		return nil // an unread graph decides nothing
	}
	paused := pausedNodes(w.Annotations)
	added, err := e.newPausedHolds(ctx, t, paused, notGoingOn(seen.holds, w.Annotations))
	if err != nil {
		return err
	}
	if len(added) > 0 {
		return e.pauseRun(ctx, t, w, append(paused, added...))
	}
	if paused == nil {
		return nil
	}
	switch step, reason := pauseOutcome(w, paused, seen.pods); step {
	case pauseLift:
		return e.endHoldPause(ctx, t, w, "")
	case pauseEnd:
		return e.endHoldPause(ctx, t, w, reason)
	}
	return nil
}

// newPausedHolds asks once per held Pod whether an agent listens, and only for
// a hold the server would resume: a hold it refuses by rule never pauses.
func (e *Executor) newPausedHolds(ctx context.Context, t *tracking, paused []string, holds []model.LiveHold) ([]string, error) {
	if e.config.HoldListeners == nil {
		return nil, nil
	}
	var added []string
	for _, h := range holds {
		if slices.Contains(paused, h.NodeID) || slices.Contains(added, h.NodeID) {
			continue
		}
		listened, err := e.holdListened(ctx, t, h)
		if err != nil {
			return nil, err
		}
		if listened && len(paused)+len(added) < maxPausedHolds {
			added = append(added, h.NodeID)
		}
	}
	return added, nil
}

// notGoingOn drops holds released to go on without a fix: they never pause again.
func notGoingOn(holds []model.LiveHold, annotations map[string]string) []model.LiveHold {
	goOn := nodeList(annotations, holdGoOnAnnotation)
	return slices.DeleteFunc(slices.Clone(holds), func(h model.LiveHold) bool { return slices.Contains(goOn, h.NodeID) })
}

// holdListened asks once per held Pod. The observer asks before it reports the
// hold: the report wakes a waiting agent, whose wait then ends.
func (e *Executor) holdListened(ctx context.Context, t *tracking, h model.LiveHold) (bool, error) {
	if e.config.HoldListeners == nil || h.State != "held" || !h.Actionable || h.AvailabilityUnknown {
		return false, nil
	}
	key := h.NodeID + "/" + h.PodUID
	if listened, seen := t.holdListened[key]; seen {
		return listened, nil
	}
	listened, err := e.config.HoldListeners.HoldListened(ctx, t.binding.RunID)
	if err != nil {
		return false, err
	}
	if t.holdListened == nil {
		t.holdListened = map[string]bool{}
	}
	t.holdListened[key] = listened
	return listened, nil
}

// pauseOutcome keeps the pause while a paused node runs (held, rerunning or
// held again after a failed resume). A failed paused node ends the run once no
// other step runs, a started Pod that still pulls or initialises included;
// otherwise the run goes on.
func pauseOutcome(w *wf.Workflow, paused []string, pods []*core.Pod) (pauseStep, string) {
	reason, running := pausedEnd(w, paused)
	switch {
	case running:
		return pauseKeep, ""
	case reason == "":
		return pauseLift, ""
	case stepStillRuns(w, pods):
		return pauseKeep, ""
	}
	return pauseEnd, reason
}

// pausedEnd says whether a paused node still runs; else it names how the first
// failed one ended, or "" when none failed for good.
func pausedEnd(w *wf.Workflow, paused []string) (string, bool) {
	reason := ""
	for _, id := range paused {
		n, ok := w.Status.Nodes[id]
		switch {
		case !ok || n.Phase == wf.NodeSucceeded || n.Phase == wf.NodeSkipped || n.Phase == wf.NodeOmitted:
		case n.Phase == wf.NodeFailed || n.Phase == wf.NodeError:
			// A failure the pipeline tolerates (continueOn) never ends the run.
			if reason == "" && !toleratedFailure(w, n, indexRetryPrefixes(w)) {
				reason = holdEnd(w, n)
			}
		default:
			return "", true
		}
	}
	return reason, false
}

// stepStillRuns: a step other than an exit handler runs, or its started Pod
// still pulls or initialises.
func stepStillRuns(w *wf.Workflow, pods []*core.Pod) bool {
	for _, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod && (n.Phase == wf.NodeRunning || n.Phase == wf.NodePending && livePod(pods, n.ID)) && !exitHandler(n, w.Status.Nodes) {
			return true
		}
	}
	return false
}

// livePod says a Pod of this node exists and has not ended. A Pending node
// without one waits for the controller, which a pause holds back: it must
// not keep the pause forever.
func livePod(pods []*core.Pod, node string) bool {
	return slices.ContainsFunc(pods, func(p *core.Pod) bool {
		return p != nil && p.Annotations["workflows.argoproj.io/node-id"] == node && p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed
	})
}

// holdEnd names how the hold ended, in the helper's own final receipt.
func holdEnd(w *wf.Workflow, n wf.NodeStatus) string {
	t := nodeTemplate(w, n, admissioncontract.MaxNestingDepth)
	if t == nil || n.Outputs == nil {
		return reasonHoldUnfixed
	}
	body := holdResultValue(t, n.Outputs)
	var r holdTerminalResult
	if len(body) > 4096 || json.Unmarshal([]byte(body), &r) != nil || !r.valid(r.PodUID) {
		return reasonHoldUnfixed
	}
	switch {
	case r.Reason == reasonHoldReleased:
		return reasonHoldReleased
	case r.Outcome == "expired":
		return reasonHoldExpired
	case r.Result != nil && r.Result.Outcome == "failed":
		return reasonResumedFailed
	}
	return reasonHoldUnfixed
}

func pausedNodes(annotations map[string]string) []string {
	return nodeList(annotations, holdPauseAnnotation)
}

// nodeList reads a JSON list of node ids kept in an annotation: nil when
// absent, empty when unreadable or over the cap.
func nodeList(annotations map[string]string, key string) []string {
	raw, ok := annotations[key]
	if !ok {
		return nil
	}
	nodes := []string{}
	if json.Unmarshal([]byte(raw), &nodes) != nil || len(nodes) > maxPausedHolds {
		// An unreadable mark still owns the pause; the run then goes on.
		return []string{}
	}
	return nodes
}

// heldRunEnd is the reason of a run the hold pause ended, or "". The run was
// decided when its hold ended: a later stop or forced cancel, while its exit
// handlers run, does not turn it into a cancellation.
func heldRunEnd(w *wf.Workflow) string {
	if !w.Spec.Shutdown.Enabled() {
		return ""
	}
	switch reason := w.Annotations[holdEndAnnotation]; reason {
	case reasonHoldReleased, reasonHoldExpired, reasonResumedFailed, reasonHoldUnfixed:
		return reason
	}
	return ""
}

func (e *Executor) pauseRun(ctx context.Context, t *tracking, w *wf.Workflow, nodes []string) error {
	raw, err := json.Marshal(nodes)
	if err != nil {
		return err
	}
	annotations := maps.Clone(w.Annotations)
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[holdPauseAnnotation] = string(raw)
	_, err = e.patchUpstream(ctx, w, []map[string]any{
		{"op": "add", "path": "/spec/suspend", "value": true},
		{"op": "add", "path": "/metadata/annotations", "value": annotations},
	})
	if err == nil {
		e.config.Logger.Info("held run paused", "run", t.binding.RunID, "workflow", w.Name, "nodes", len(nodes))
	}
	return err
}

// endHoldPause lifts the pause, or with a reason ends the run in the same
// write as the stop, so no step can start between the two.
func (e *Executor) endHoldPause(ctx context.Context, t *tracking, w *wf.Workflow, reason string) error {
	r, err := e.config.Runs.Run(ctx, t.binding.RunID)
	if err != nil {
		return err
	}
	annotations := maps.Clone(w.Annotations)
	delete(annotations, holdPauseAnnotation)
	var stop []map[string]any
	if reason != "" {
		if err = e.verifyObserved(ctx, t.binding, w); err != nil {
			return err
		}
		// Read last, right before the write: a user's saved stop wins, and its
		// own stop ends the run as cancelled. A stop saved after this read
		// finds the run already ended by its hold, which decided first.
		obligations, err := e.config.Runs.Obligations(ctx, t.binding.RunID)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(obligations, func(o stateport.Obligation) bool { return o.Kind == "stop" }) {
			return nil
		}
		// The stop ends a pending step-only retry too: its fence must not
		// outlive the run into a resumed successor.
		delete(annotations, upstreamRetryAnnotation)
		stop = []map[string]any{{"op": "add", "path": "/spec/shutdown", "value": wf.ShutdownStrategyStop}}
	}
	changes := append([]map[string]any{{"op": "add", "path": "/spec/suspend", "value": suspendWithout(annotations, r.Admission.Workflow.Spec.Suspend)}}, stop...)
	if reason != "" {
		annotations[holdEndAnnotation] = reason
	}
	changes = append(changes, map[string]any{"op": "add", "path": "/metadata/annotations", "value": annotations})
	if _, err = e.patchUpstream(ctx, w, changes); err != nil {
		return err
	}
	e.config.Logger.Info("held run pause ended", "run", t.binding.RunID, "workflow", w.Name, "reason", reason)
	return nil
}

// suspendWithout is spec.suspend once one owner let go of it: still true while
// the other owner's annotation remains, else the admitted value.
func suspendWithout(annotations map[string]string, admitted *bool) any {
	if annotations[holdPauseAnnotation] != "" || annotations[upstreamRetryAnnotation] != "" {
		return true
	}
	return admitted
}

// dropPausedHold takes a node out of the pause when a step-only resume retries
// it: from then on the upstream retry fences its Pods.
func dropPausedHold(annotations map[string]string, node string) {
	if _, ok := annotations[holdPauseAnnotation]; !ok {
		return
	}
	nodes := slices.DeleteFunc(pausedNodes(annotations), func(id string) bool { return id == node })
	if len(nodes) == 0 {
		delete(annotations, holdPauseAnnotation)
		return
	}
	raw, _ := json.Marshal(nodes)
	annotations[holdPauseAnnotation] = string(raw)
}

// withoutHoldPause undoes the observer's own writes before a spec comparison:
// the hold pause and the stop that ended a held run do not change the sealed run.
func withoutHoldPause(sealed, live *wf.Workflow) *wf.Workflow {
	paused, ended := pausedOnlyByHold(live), heldRunEnd(live) != ""
	if !paused && !ended {
		return live
	}
	live = live.DeepCopy()
	if paused {
		live.Spec.Suspend = sealed.Spec.Suspend
	}
	if ended {
		live.Spec.Shutdown = sealed.Spec.Shutdown
		live.Spec.Suspend = sealed.Spec.Suspend
	}
	return live
}

// pausedOnlyByHold reports a suspend that only the hold pause owns.
func pausedOnlyByHold(w *wf.Workflow) bool {
	return w.Annotations[holdPauseAnnotation] != "" && w.Annotations[upstreamRetryAnnotation] == ""
}
