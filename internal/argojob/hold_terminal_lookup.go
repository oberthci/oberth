package argojob

import (
	"cmp"
	"context"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
)

const terminalHoldLookupAllowance = 8
const terminalHoldRetryInterval = 2 * time.Second
const terminalHoldPassInterval = 100 * time.Millisecond

type holdReportInput struct {
	graph      holdDiscoveryGraph
	pods       []*core.Pod
	steps      []stepmodel.RunStep
	diagnostic *stepmodel.NativeDiagnostic
}

type terminalHoldScan struct {
	tracking   *tracking
	workflow   *wf.Workflow
	steps      []stepmodel.RunStep
	diagnostic *stepmodel.NativeDiagnostic
	remaining  int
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

func terminalHoldNodes(t *tracking, w *wf.Workflow) []wf.NodeStatus {
	nodes := []wf.NodeStatus{}
	for _, n := range w.Status.Nodes {
		if n.Type == wf.NodeTypePod && n.Fulfilled() && holdArmed(w, n) {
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

func (e *Executor) terminalHoldPod(ctx context.Context, pass *terminalHoldScan, n wf.NodeStatus) (*core.Pod, bool, error) {
	if e.config.Pods == nil {
		return nil, false, nil
	}
	key, now := terminalHoldIdentity(n), e.config.Now()
	previous, checked := pass.tracking.terminalHoldChecks[key]
	// An authoritative absence is final only for these fulfilled attempts.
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
