package argojob

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// A held run pauses (#2618). The native observer is the one owner of the hold
// pause: while a failed step of an assisted run is held, an agent listens and
// the step has cleared resume policy, spec.suspend keeps new steps from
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

// heldPass is one observation of the hold helpers and native Pods.
type heldPass struct {
	holds          []model.LiveHold
	pods           []*core.Pod
	receiptPending []string
}

func (e *Executor) steerHoldPause(ctx context.Context, t *tracking, w *wf.Workflow, seen heldPass) error {
	if holdPauseClosed(t, w) || unreadHoldGraph(w) {
		return nil
	}
	owned := pausedNodes(w.Annotations)
	members := seen.reconcileOwnedHolds(w, owned)
	seen.pruneHoldAttendance(t, w, owned)
	if err := e.attendHoldBatch(ctx, t, seen, members); err != nil {
		return err
	}
	members, unresolved := seen.addAttendedHolds(t, w, members)
	if len(members) > 0 {
		if !slices.Equal(owned, members) {
			return e.pauseRun(ctx, t, w, members)
		}
		unresolved = unresolved || seen.pendingDiscovery(w)
	}
	if owned == nil || unresolved {
		return nil
	}
	reason, pending := pauseOutcome(w, members, seen.pods)
	if pending {
		return nil
	}
	return e.endHoldPause(ctx, t, holdPauseGraph{workflow: w, pods: seen.pods}, reason)
}

func holdPauseClosed(t *tracking, w *wf.Workflow) bool {
	return t.child != nil || terminalWorkflow(w) || w.DeletionTimestamp != nil || w.Spec.Shutdown != "" || w.Annotations[holdCleanupAnnotation] != ""
}

func (s heldPass) pendingDiscovery(w *wf.Workflow) bool {
	return slices.ContainsFunc(s.holds, func(h model.LiveHold) bool {
		n, ok := w.Status.Nodes[h.NodeID]
		return (h.AvailabilityUnknown || h.ResumePending()) && ok && !n.Fulfilled()
	})
}

func unreadHoldGraph(w *wf.Workflow) bool {
	return w.Status.OffloadNodeStatusVersion != "" && len(w.Status.Nodes) == 0
}

type holdPauseKey struct {
	Node string `json:"node"`
	UID  string `json:"uid"`
}

type pausedHold struct {
	holdPauseKey
	AwaitingReceipt bool `json:"awaitingReceipt,omitempty"`
}

func holdKey(h model.LiveHold) holdPauseKey {
	return holdPauseKey{Node: h.NodeID, UID: h.PodUID}
}

type holdAttendance uint8

const (
	holdUnattended holdAttendance = iota
	holdReserved
	holdAttended
)

// Match the verified identity even when the main container has stopped and
// disappeared from hold discovery before its Workflow node has caught up.
func (s heldPass) holdAttempt(w *wf.Workflow, key holdPauseKey) (model.LiveHold, bool) {
	for _, h := range s.holds {
		if h.NodeID == key.Node {
			return h, h.PodUID == key.UID
		}
	}
	pod := boundPod(w, w.Status.Nodes[key.Node], s.pods)
	return model.LiveHold{}, pod == nil || string(pod.UID) == key.UID
}

// A release decides the hold; it is not a refusal to offer it.
func refusedHold(h model.LiveHold) bool {
	releasing := h.Reason == model.HoldReleasePendingReason || h.Reason == model.HoldReleasedReason
	return h.State == "held" && !h.AvailabilityUnknown && !h.Actionable && !h.ResumePending() && !releasing
}

// An attended hold that expires before eligibility spends no assist. A release
// or a rerun accepted between observations still decides it.
func assistDecided(w *wf.Workflow, n wf.NodeStatus, uid string) bool {
	r := nativeHoldResult(w, n, uid)
	return r != nil && (r.Result != nil || r.Reason == reasonHoldReleased)
}

// Only provisional Workflow members can leave without an assist outcome.
func (s heldPass) reconcileOwnedHolds(w *wf.Workflow, owned []pausedHold) []pausedHold {
	var members []pausedHold
	for _, member := range owned {
		if member.AwaitingReceipt {
			var keep bool
			member, keep = s.reconcileReceiptWait(w, member)
			if !keep {
				continue
			}
		}
		members = append(members, member)
	}
	return members
}

func (s heldPass) reconcileReceiptWait(w *wf.Workflow, member pausedHold) (pausedHold, bool) {
	h, same := s.holdAttempt(w, member.holdPauseKey)
	n, exists := w.Status.Nodes[member.Node]
	if !same || !exists {
		return member, false
	}
	if n.Phase.Completed() {
		if !n.Fulfilled() {
			return member, true
		}
		member.AwaitingReceipt = false
		return member, assistDecided(w, n, member.UID)
	}
	if !h.AvailabilityUnknown && (h.Actionable || h.State == "rerunning") {
		member.AwaitingReceipt = false
	}
	return member, !refusedHold(h)
}

func (s heldPass) pruneHoldAttendance(t *tracking, w *wf.Workflow, owned []pausedHold) {
	for key, saved := range t.holdListened {
		h, same := s.holdAttempt(w, key)
		n, exists := w.Status.Nodes[key.Node]
		transferred := slices.ContainsFunc(owned, func(member pausedHold) bool { return member.holdPauseKey == key })
		switch {
		case transferred || !same || !exists || refusedHold(h):
			delete(t.holdListened, key)
		case saved == holdAttended || !n.Fulfilled():
		case saved == holdReserved && assistDecided(w, n, key.UID):
			t.holdListened[key] = holdAttended
		default:
			delete(t.holdListened, key)
		}
	}
}

func (e *Executor) attendHoldBatch(ctx context.Context, t *tracking, seen heldPass, members []pausedHold) error {
	candidates, attended, unchecked := seen.attendanceCandidates(t, members)
	if !attended && unchecked && e.config.HoldListeners != nil {
		listened, err := e.config.HoldListeners.HoldListened(ctx, t.binding.RunID)
		if err != nil {
			return err
		}
		attended = listened
	}
	saveHoldBatchAttendance(t, candidates, attended)
	return nil
}

// A wait covers the batch, including a reservation that can become a member
// on this pass. Decide that before any unchecked sibling asks again.
func (s heldPass) attendanceCandidates(t *tracking, members []pausedHold) ([]model.LiveHold, bool, bool) {
	attended := len(members) > 0
	for _, saved := range t.holdListened {
		attended = attended || saved == holdAttended
	}
	var candidates []model.LiveHold
	unchecked := false
	for _, h := range s.holds {
		if !verifiedHoldCandidate(t, h) || containsPausedNode(members, h.NodeID) {
			continue
		}
		saved, checked := t.holdListened[holdKey(h)]
		canFence := h.Actionable || slices.Contains(s.receiptPending, h.NodeID)
		attended = attended || saved == holdReserved && canFence
		unchecked = unchecked || !checked
		candidates = append(candidates, h)
	}
	return candidates, attended, unchecked
}

func verifiedHoldCandidate(t *tracking, h model.LiveHold) bool {
	return h.BoundTo(t.binding.RunID) && h.State == "held" && (h.Actionable || h.ResumePending())
}

func saveHoldBatchAttendance(t *tracking, candidates []model.LiveHold, attended bool) {
	if len(candidates) > 0 && t.holdListened == nil {
		t.holdListened = make(map[holdPauseKey]holdAttendance)
	}
	for _, h := range candidates {
		key := holdKey(h)
		switch {
		case t.holdListened[key] == holdAttended:
		case attended && h.Actionable:
			t.holdListened[key] = holdAttended
		case attended:
			t.holdListened[key] = holdReserved
		case h.Actionable:
			t.holdListened[key] = holdUnattended
		}
	}
}

func (s heldPass) addAttendedHolds(t *tracking, w *wf.Workflow, members []pausedHold) ([]pausedHold, bool) {
	unresolved := false
	keys := slices.SortedFunc(maps.Keys(t.holdListened), func(a, b holdPauseKey) int {
		return cmp.Or(cmp.Compare(a.Node, b.Node), cmp.Compare(a.UID, b.UID))
	})
	for _, key := range keys {
		if len(members) >= maxPausedHolds {
			break
		}
		saved := t.holdListened[key]
		if saved == holdUnattended || containsPausedNode(members, key.Node) {
			continue
		}
		switch {
		case slices.Contains(s.receiptPending, key.Node):
			members = append(members, pausedHold{holdPauseKey: key, AwaitingReceipt: saved == holdReserved})
		case saved == holdAttended:
			if s.attendedHoldObserved(w, key) {
				members = append(members, pausedHold{holdPauseKey: key})
			} else {
				unresolved = true
			}
		}
	}
	return members, unresolved
}

func (s heldPass) attendedHoldObserved(w *wf.Workflow, key holdPauseKey) bool {
	h, _ := s.holdAttempt(w, key)
	return w.Status.Nodes[key.Node].Phase.Completed() || h.NodeID != "" && !h.AvailabilityUnknown && !h.ResumePending()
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

// pauseOutcome keeps the pause while a paused node runs (held, rerunning or
// held again after a failed resume). A failed paused node ends the run once no
// other step runs, a started Pod that still pulls or initialises included;
// otherwise the run goes on.
func pauseOutcome(w *wf.Workflow, paused []pausedHold, pods []*core.Pod) (string, bool) {
	reason, running := pausedEnd(w, paused)
	return reason, running || reason != "" && stepsDraining(w, pods)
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
	if err != nil {
		return e.holdPauseWriteError(ctx, w, err)
	}
	e.config.Logger.Info("held run paused", "run", t.binding.RunID, "workflow", w.Name, "nodes", len(nodes))
	return nil
}

var errHoldPauseConflict = errors.New("workflow write conflict")

func (e *Executor) holdPauseWriteError(ctx context.Context, w *wf.Workflow, err error) error {
	if apierrors.IsConflict(err) {
		return errors.Join(errHoldPauseConflict, err)
	}
	if apierrors.IsInvalid(err) {
		// JSON Patch test failures are 422. A fresh version on the same
		// Workflow proves the controller could invalidate this write.
		fresh, getErr := e.config.Workflows.Get(ctx, w.Name, meta.GetOptions{})
		if getErr == nil && fresh != nil && fresh.UID == w.UID && fresh.ResourceVersion != w.ResourceVersion {
			return errors.Join(errHoldPauseConflict, err)
		}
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
		return e.holdPauseWriteError(ctx, w, err)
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
