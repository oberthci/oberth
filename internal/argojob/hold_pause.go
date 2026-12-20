package argojob

import (
	"cmp"
	"context"
	"encoding/json"
	"maps"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
)

// A held run pauses (#2618). The native observer is the one owner of the hold
// pause: while a failed step of an assisted run is held, an agent listens and
// the server would accept the step's resume, spec.suspend keeps new steps from
// starting and the steps already running finish. When every paused hold has
// passed the run goes on. A final failure drains the running steps, allows
// failure cleanup and exit handlers, and fails with the hold end's words.
//
// The hold pause binds each node to its held Pod across restarts. The upstream retry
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
	if holdPauseClosed(t, w) || unreadHoldGraph(w) {
		return nil
	}
	paused := pausedNodes(w.Annotations)
	if err := e.rememberPauseListeners(ctx, t, w, paused, seen.holds); err != nil {
		return err
	}
	if added := pendingPausedHolds(t, w, paused, seen.holds); len(added) > 0 {
		return e.pauseRun(ctx, t, w, append(paused, added...))
	}
	if paused == nil || pendingHoldDiscovery(w, seen.holds) {
		return nil
	}
	step, reason := pauseOutcome(w, paused, seen.pods)
	if step == pauseKeep {
		return nil
	}
	return e.endHoldPause(ctx, t, holdPauseGraph{workflow: w, pods: seen.pods}, reason)
}

func holdPauseClosed(t *tracking, w *wf.Workflow) bool {
	return t.child != nil || terminalWorkflow(w) || w.DeletionTimestamp != nil || w.Spec.Shutdown != "" || w.Annotations[holdCleanupAnnotation] != ""
}

func pendingHoldDiscovery(w *wf.Workflow, holds []model.LiveHold) bool {
	return slices.ContainsFunc(holds, func(h model.LiveHold) bool {
		n, ok := w.Status.Nodes[h.NodeID]
		return (h.AvailabilityUnknown || h.ResumePending()) && ok && !n.Fulfilled()
	})
}

func unreadHoldGraph(w *wf.Workflow) bool {
	return w.Status.OffloadNodeStatusVersion != "" && len(w.Status.Nodes) == 0
}

type pausedHold struct {
	Node string `json:"node"`
	UID  string `json:"uid"`
}

type holdAttendance uint8

const (
	holdUnattended holdAttendance = iota
	holdAwaitingEligibility
	holdAttended
)

// A wait covers the whole attended pause, including holds discovered on a
// later pass. A temporary refusal reserves attendance for its verified Pod.
// Once eligible, that decision survives write conflicts until the Workflow
// owns it, even if the Pod finishes first.
func (e *Executor) rememberPauseListeners(ctx context.Context, t *tracking, w *wf.Workflow, paused []pausedHold, holds []model.LiveHold) error {
	if e.config.HoldListeners == nil {
		return nil
	}
	attended := pruneHoldAttendance(t, w, holds) || len(paused) > 0
	unchecked := uncheckedHoldAttendance(t, paused, holds, attended)
	if len(unchecked) == 0 {
		return nil
	}
	listened, err := e.config.HoldListeners.HoldListened(ctx, t.binding.RunID)
	if err != nil {
		return err
	}
	for _, h := range unchecked {
		saveHoldAttendance(t, h, listened)
	}
	return nil
}

func uncheckedHoldAttendance(t *tracking, paused []pausedHold, holds []model.LiveHold, attended bool) []model.LiveHold {
	if t.holdListened == nil {
		t.holdListened = make(map[pausedHold]holdAttendance)
	}
	var unchecked []model.LiveHold
	for _, h := range holds {
		if !h.BoundTo(t.binding.RunID) || h.State != "held" || permanentlyRefused(h) || containsPausedNode(paused, h.NodeID) {
			continue
		}
		previous, seen := t.holdListened[pausedHold{h.NodeID, h.PodUID}]
		switch {
		case previous == holdAttended:
		case attended || previous == holdAwaitingEligibility:
			saveHoldAttendance(t, h, true)
		case !seen:
			unchecked = append(unchecked, h)
		}
	}
	return unchecked
}

func saveHoldAttendance(t *tracking, h model.LiveHold, listened bool) {
	key := pausedHold{h.NodeID, h.PodUID}
	switch {
	case listened && h.Actionable:
		t.holdListened[key] = holdAttended
	case listened:
		t.holdListened[key] = holdAwaitingEligibility
	case h.Actionable:
		t.holdListened[key] = holdUnattended
	}
}

func pruneHoldAttendance(t *tracking, w *wf.Workflow, holds []model.LiveHold) bool {
	attended := false
	for key, saved := range t.holdListened {
		i := slices.IndexFunc(holds, func(h model.LiveHold) bool { return h.NodeID == key.Node })
		if i >= 0 {
			h := holds[i]
			closedBeforeEligibility := saved == holdAwaitingEligibility && !h.AvailabilityUnknown && h.State != "held"
			if h.PodUID != key.UID || permanentlyRefused(h) || closedBeforeEligibility {
				delete(t.holdListened, key)
				continue
			}
		} else if saved != holdAttended || !w.Status.Nodes[key.Node].Phase.Completed() {
			delete(t.holdListened, key)
			continue
		}
		attended = attended || saved == holdAttended
	}
	return attended
}

func permanentlyRefused(h model.LiveHold) bool {
	return !h.AvailabilityUnknown && h.State == "held" && !h.Actionable && !h.ResumePending()
}

func containsPausedNode(holds []pausedHold, node string) bool {
	return slices.ContainsFunc(holds, func(h pausedHold) bool { return h.Node == node })
}

func pendingHoldPause(t *tracking) bool {
	for _, pending := range t.holdListened {
		if pending != holdUnattended {
			return true
		}
	}
	return false
}

func pendingPausedHolds(t *tracking, w *wf.Workflow, paused []pausedHold, holds []model.LiveHold) []pausedHold {
	keys := slices.SortedFunc(maps.Keys(t.holdListened), func(a, b pausedHold) int {
		return cmp.Or(cmp.Compare(a.Node, b.Node), cmp.Compare(a.UID, b.UID))
	})
	var added []pausedHold
	for _, key := range keys {
		if len(paused)+len(added) >= maxPausedHolds {
			break
		}
		if t.holdListened[key] != holdAttended || containsPausedNode(paused, key.Node) || containsPausedNode(added, key.Node) {
			continue
		}
		if pendingHoldMatches(w, key, holds) {
			added = append(added, key)
		}
	}
	return added
}

func pendingHoldMatches(w *wf.Workflow, key pausedHold, holds []model.LiveHold) bool {
	i := slices.IndexFunc(holds, func(h model.LiveHold) bool { return h.NodeID == key.Node })
	if i >= 0 {
		h := holds[i]
		return h.PodUID == key.UID && !h.AvailabilityUnknown && !h.ResumePending()
	}
	n, ok := w.Status.Nodes[key.Node]
	return ok && n.Phase.Completed()
}

// pauseOutcome keeps the pause while a paused node runs (held, rerunning or
// held again after a failed resume). A failed paused node ends the run once no
// other step runs, a started Pod that still pulls or initialises included;
// otherwise the run goes on.
func pauseOutcome(w *wf.Workflow, paused []pausedHold, pods []*core.Pod) (pauseStep, string) {
	reason, running := pausedEnd(w, paused)
	switch {
	case running:
		return pauseKeep, ""
	case reason == "":
		return pauseLift, ""
	case stepsDraining(w, pods):
		return pauseKeep, ""
	}
	return pauseEnd, reason
}

// pausedEnd says whether a paused node still runs; else it names how the first
// failed one ended, or "" when none failed for good.
func pausedEnd(w *wf.Workflow, paused []pausedHold) (string, bool) {
	reason := ""
	for _, hold := range paused {
		n, ok := w.Status.Nodes[hold.Node]
		switch {
		case !ok:
		case !n.Fulfilled():
			return "", true
		case n.Phase == wf.NodeSucceeded || n.Phase == wf.NodeSkipped || n.Phase == wf.NodeOmitted:
		case n.Phase == wf.NodeFailed || n.Phase == wf.NodeError:
			if reason == "" {
				reason = holdEnd(w, n, hold.UID)
			}
		default:
			return "", true
		}
	}
	return reason, false
}

// Drain started Pods, including completed Pods whose task results have yet
// to sync. Argo needs those results to settle the DAG and run its cleanup.
func stepsDraining(w *wf.Workflow, pods []*core.Pod) bool {
	for _, n := range w.Status.Nodes {
		if n.Type != wf.NodeTypePod || n.Fulfilled() || exitHandler(n, w.Status.Nodes) {
			continue
		}
		if n.Phase.Completed() || n.Phase == wf.NodeRunning || n.Phase == wf.NodePending && livePod(pods, n.ID) {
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
func holdEnd(w *wf.Workflow, n wf.NodeStatus, uid string) string {
	r := nativeHoldResult(w, n, uid)
	if r == nil {
		return reasonHoldUnfixed
	}
	switch {
	case r.Reason == reasonHoldReleased:
		if goOnReleased(w, n.ID, r) {
			return ""
		}
		return reasonHoldReleased
	case r.Result != nil && r.Result.Generation == r.Generation && r.Result.Outcome == "failed":
		return reasonResumedFailed
	case r.Outcome == "expired":
		return reasonHoldExpired
	}
	return reasonHoldUnfixed
}

func pausedNodes(annotations map[string]string) []pausedHold {
	return nodeList[pausedHold](annotations, holdPauseAnnotation)
}

// nodeList reads a JSON list of node records kept in an annotation: nil when
// absent, empty when unreadable or over the cap.
func nodeList[T any](annotations map[string]string, key string) []T {
	raw, ok := annotations[key]
	if !ok {
		return nil
	}
	nodes := []T{}
	if json.Unmarshal([]byte(raw), &nodes) != nil || len(nodes) > maxPausedHolds {
		// An unreadable mark still owns the pause; the run then goes on.
		return []T{}
	}
	return nodes
}

// heldRunEnd is the reason of a run the hold pause ended, or "". The run was
// decided when its hold ended: a later stop or forced cancel, while its exit
// handlers run, does not turn it into a cancellation.
func heldRunEnd(w *wf.Workflow) string {
	if !w.Spec.Shutdown.Enabled() && w.Annotations[holdCleanupAnnotation] == "" {
		return ""
	}
	switch reason := w.Annotations[holdEndAnnotation]; reason {
	case reasonHoldReleased, reasonHoldExpired, reasonResumedFailed, reasonHoldUnfixed:
		return reason
	}
	return ""
}

func (e *Executor) pauseRun(ctx context.Context, t *tracking, w *wf.Workflow, nodes []pausedHold) error {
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
		for _, h := range nodes {
			t.holdListened[h] = holdUnattended // the Workflow owns this decision now
		}
		e.config.Logger.Info("held run paused", "run", t.binding.RunID, "workflow", w.Name, "nodes", len(nodes))
	}
	return err
}

// endHoldPause lifts the pause and applies any necessary stop or cleanup
// restriction in one write, so no unrelated step can start between them.
func (e *Executor) endHoldPause(ctx context.Context, t *tracking, graph holdPauseGraph, reason string) error {
	w := graph.workflow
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
		stop, err = holdStopChanges(ctx, graph, annotations)
		if err != nil {
			return err
		}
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
	nodes := slices.DeleteFunc(pausedNodes(annotations), func(h pausedHold) bool { return h.Node == node })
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
		restoreCleanupTarget(sealed, live)
		live.Spec.Shutdown = sealed.Spec.Shutdown
		live.Spec.Suspend = sealed.Spec.Suspend
	}
	return live
}

// pausedOnlyByHold reports a suspend that only the hold pause owns.
func pausedOnlyByHold(w *wf.Workflow) bool {
	return w.Annotations[holdPauseAnnotation] != "" && w.Annotations[upstreamRetryAnnotation] == ""
}
