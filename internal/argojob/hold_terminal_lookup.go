package argojob

import (
	"cmp"
	"context"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
)

const terminalHoldLookupAllowance = 8
const terminalHoldRetryInterval = 2 * time.Second
const terminalHoldPassInterval = 100 * time.Millisecond

type terminalHoldScan struct {
	tracking  *tracking
	workflow  *wf.Workflow
	remaining int
}

type terminalHoldCheck struct {
	at           time.Time
	pod          *core.Pod
	err          error
	lostReported bool
}

// A node ID identifies the physical native attempt within this bound Workflow.
// StartedAt also distinguishes replacement attempt data under a reused node ID.
func terminalHoldIdentity(n wf.NodeStatus) string {
	return n.ID + "/" + n.StartedAt.UTC().Format(time.RFC3339Nano)
}

func (e *Executor) terminalHoldsChecked(t *tracking, w *wf.Workflow, pods []*core.Pod) bool {
	if e.config.Pods == nil {
		return true
	}
	for _, n := range w.Status.Nodes {
		if n.Type != wf.NodeTypePod || !n.Fulfilled() || !holdArmed(w, n) || boundPod(w, n, pods) != nil {
			continue
		}
		if _, checked := t.terminalHoldChecks[terminalHoldIdentity(n)]; !checked {
			return false
		}
	}
	return true
}

func terminalHoldNodes(t *tracking, w *wf.Workflow, pods []*core.Pod) []wf.NodeStatus {
	nodes := []wf.NodeStatus{}
	for _, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod && holdArmed(w, n) && holdEndCandidate(t, w, n, pods) {
			nodes = append(nodes, n)
		}
	}
	// Unchecked identities precede old checks; ties use stable native IDs.
	slices.SortFunc(nodes, func(a, b wf.NodeStatus) int {
		if order := t.terminalHoldChecks[terminalHoldIdentity(a)].at.Compare(t.terminalHoldChecks[terminalHoldIdentity(b)].at); order != 0 {
			return order
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return nodes
}

func holdEndCandidate(t *tracking, w *wf.Workflow, n wf.NodeStatus, pods []*core.Pod) bool {
	if n.Fulfilled() {
		return true
	}
	p := boundPod(w, n, pods)
	if p != nil {
		return nativeHoldPodLoss(p) != ""
	}
	// A cache miss warrants an API read only when this attempt had a bound Pod.
	uid, _ := holdFailurePod(projectionInput{previousNodes: t.previousNodes}, n, nil)
	return uid != "" && n.Phase == wf.NodeRunning
}

func (e *Executor) terminalHoldPod(ctx context.Context, pass *terminalHoldScan, n wf.NodeStatus) (*core.Pod, bool, error) {
	if e.config.Pods == nil {
		return nil, false, nil
	}
	key, now := terminalHoldIdentity(n), e.config.Now()
	previous, checked := pass.tracking.terminalHoldChecks[key]
	// An authoritative absence is final for this previously bound attempt.
	if checked && (previous.pod == nil && previous.err == nil || now.Before(previous.at.Add(terminalHoldRetryInterval))) {
		return previous.pod, false, previous.err
	}
	if pass.remaining == 0 {
		return nil, true, previous.err
	}
	pass.remaining--
	p, err := e.lookupBoundPod(ctx, pass.workflow, n)
	if pass.tracking.terminalHoldChecks == nil {
		pass.tracking.terminalHoldChecks = map[string]terminalHoldCheck{}
	}
	pass.tracking.terminalHoldChecks[key] = terminalHoldCheck{at: now, pod: p.DeepCopy(), err: err}
	return p, false, err
}
