package argojob

import (
	"slices"
	"strconv"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Read other runs only from the existing pipeline-namespace Pod cache.
func (e *Executor) workspaceVolumeOccupants(in *Projection) {
	if health, ok := e.config.Cache.(interface{ Healthy() bool }); ok && !health.Healthy() {
		in.VolumePodsUnknown = true
		return
	}
	cache, ok := e.config.Cache.(interface {
		PodsOnNode(string) []*core.Pod
		UnassignedPods() []*core.Pod
	})
	if !ok {
		return
	}
	seen := map[string]bool{}
	for _, p := range in.Pods {
		if !volumePlacementWait(p) || !controlledBy(in.Workflow, p) {
			continue
		}
		nodes, bindings := boundVolumeNodes(p, in.WorkspaceVolumes, in.Nodes)
		if len(bindings) == 0 || len(nodes) != 1 || seen[nodes[0].Name] {
			continue
		}
		name := nodes[0].Name
		if len(seen) == 0 {
			// Bindings only move from unassigned to assigned; read in that order.
			in.VolumeNodePods = append(in.VolumeNodePods, cache.UnassignedPods()...)
		}
		in.VolumeNodePods = append(in.VolumeNodePods, cache.PodsOnNode(name)...)
		seen[name] = true
	}
}

func externalPinnedShortage(in projectionInput, p *core.Pod, n *core.Node, resource string) bool {
	condition := unschedulableCondition(p)
	if in.volumePodsUnknown || n.Spec.Unschedulable || p.Status.NominatedNodeName != "" {
		return false
	}
	return shortageOnVolumeNode(condition.Message, resource) && !runOnNode(in, n.Name, condition.LastTransitionTime)
}

func runOnNode(in projectionInput, node string, verdict meta.Time) bool {
	mayFree := func(p *core.Pod) bool {
		if p == nil || p.Namespace != in.w.Namespace || !observedRunPod(in.w, p) {
			return false
		}
		// A Pending peer may be assumed by the scheduler before its bind arrives.
		if p.Spec.NodeName == "" {
			return p.Status.Phase == core.PodPending && unschedulableCondition(p) == nil
		}
		if p.Spec.NodeName != node {
			return false
		}
		if p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed {
			return true
		}
		return !podReleasedBefore(p, verdict)
	}
	return slices.ContainsFunc(in.pods, mayFree) || slices.ContainsFunc(in.volumeNodePods, mayFree)
}

func observedRunPod(w *wf.Workflow, p *core.Pod) bool {
	if controlledBy(w, p) {
		return true
	}
	owner := meta.GetControllerOf(p)
	if owner == nil || owner.UID == "" || owner.Name == w.Name {
		return false
	}
	peer := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: p.Labels["workflows.argoproj.io/workflow"], UID: owner.UID}}
	return controlledBy(peer, p)
}

// A scheduler condition that predates a release cannot prove permanent shortage.
// Without a finish time for every container the peer may still free space.
func podReleasedBefore(p *core.Pod, verdict meta.Time) bool {
	if verdict.IsZero() || p.DeletionTimestamp != nil && !p.DeletionTimestamp.Before(&verdict) {
		return false
	}

	pending := podContainerNames(&p.Spec)
	if len(pending) == 0 {
		return false
	}
	for _, statuses := range [][]core.ContainerStatus{p.Status.ContainerStatuses, p.Status.InitContainerStatuses, p.Status.EphemeralContainerStatuses} {
		for _, status := range statuses {
			end := status.State.Terminated
			if status.Name == "" || !pending[status.Name] || end == nil || end.FinishedAt.IsZero() || !end.FinishedAt.Before(&verdict) {
				return false
			}
			delete(pending, status.Name)
		}
	}
	return len(pending) == 0
}

func podContainerNames(spec *core.PodSpec) map[string]bool {
	names := map[string]bool{}
	for _, c := range spec.Containers {
		names[c.Name] = true
	}
	for _, c := range spec.InitContainers {
		names[c.Name] = true
	}
	for _, c := range spec.EphemeralContainers {
		names[c.Name] = true
	}
	return names
}

// Aggregate shortages are attributable only when every other counted node was
// excluded by volume affinity or placement node names. Ignore preemption.
func shortageOnVolumeNode(message, resource string) bool {
	message, _, _ = strings.Cut(message, ". preemption:")
	message, _, _ = strings.Cut(message, ". no new claims to deallocate, preemption:")
	count, reasons, ok := strings.Cut(strings.TrimPrefix(message, "0/"), " nodes are available: ")
	if !ok || !strings.HasPrefix(message, "0/") {
		return false
	}
	nodes, err := strconv.Atoi(count)
	if err != nil || nodes < 1 {
		return false
	}
	shortage, affinity := 0, 0
	for _, reason := range strings.Split(strings.TrimSuffix(reasons, "."), ", ") {
		n, text := countedSchedulingReason(reason)
		if n == 0 {
			return false
		}
		switch text {
		case "Insufficient " + resource:
			shortage += n
		case "node(s) didn't match PersistentVolume's node affinity", "node(s) did not match PersistentVolume node affinity", "node(s) had volume node affinity conflict", "node(s) didn't satisfy plugin(s) [NodeAffinity]":
			affinity += n
		default:
			return false
		}
	}
	return shortage == 1 && affinity == nodes-1
}

func countedSchedulingReason(reason string) (int, string) {
	number, text, _ := strings.Cut(reason, " ")
	n, err := strconv.Atoi(number)
	if err != nil || n < 1 {
		return 0, ""
	}
	return n, text
}
