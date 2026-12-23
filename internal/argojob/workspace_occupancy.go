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
	cache, ok := e.config.Cache.(interface{ PodsOnNode(string) []*core.Pod })
	if !ok {
		return
	}
	seen := map[string]bool{}
	for _, p := range in.Pods {
		if !volumePlacementWait(p) || !controlledBy(in.Workflow, p) {
			continue
		}
		nodes, _ := boundVolumeNodes(p, in.WorkspaceVolumes, in.Nodes)
		for _, n := range nodes {
			if !seen[n.Name] {
				in.VolumeNodePods = append(in.VolumeNodePods, cache.PodsOnNode(n.Name)...)
				seen[n.Name] = true
			}
		}
	}
}

func externalPinnedShortage(in projectionInput, p *core.Pod, n *core.Node, resource string) bool {
	condition := unschedulableCondition(p)
	return !n.Spec.Unschedulable && shortageOnVolumeNode(condition.Message, resource) && !runOnNode(in, n.Name, condition.LastTransitionTime)
}

func runOnNode(in projectionInput, node string, verdict meta.Time) bool {
	mayFree := func(p *core.Pod) bool {
		if p == nil || p.Namespace != in.w.Namespace || p.Spec.NodeName != node {
			return false
		}
		owner := meta.GetControllerOf(p)
		if owner == nil || owner.UID == "" || owner.Name == in.w.Name && !controlledBy(in.w, p) {
			return false
		}
		w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: p.Labels["workflows.argoproj.io/workflow"], UID: owner.UID}}
		if !controlledBy(w, p) {
			return false
		}
		if p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed {
			return true
		}
		return !podReleasedBefore(p, verdict)
	}
	return slices.ContainsFunc(in.pods, mayFree) || slices.ContainsFunc(in.volumeNodePods, mayFree)
}

// A scheduler condition that predates a release cannot prove permanent shortage.
// Missing timestamps are ambiguous and keep the released waiting behavior.
func podReleasedBefore(p *core.Pod, verdict meta.Time) bool {
	if verdict.IsZero() {
		return false
	}
	var end meta.Time
	if p.DeletionTimestamp != nil {
		end = *p.DeletionTimestamp
	}
	for _, statuses := range [][]core.ContainerStatus{p.Status.ContainerStatuses, p.Status.InitContainerStatuses, p.Status.EphemeralContainerStatuses} {
		for _, s := range statuses {
			if s.State.Terminated != nil && end.Before(&s.State.Terminated.FinishedAt) {
				end = s.State.Terminated.FinishedAt
			}
		}
	}
	return !end.IsZero() && end.Before(&verdict)
}

// Aggregate shortages are attributable only when every other counted node was
// rejected for volume affinity. Ignore preemption's separate aggregate verdict.
func shortageOnVolumeNode(message, resource string) bool {
	message, _, _ = strings.Cut(message, ". preemption:")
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
		number, text, ok := strings.Cut(reason, " ")
		n, err := strconv.Atoi(number)
		if !ok || err != nil || n < 1 {
			return false
		}
		switch text {
		case "Insufficient " + resource:
			shortage += n
		case "node(s) didn't match PersistentVolume's node affinity", "node(s) did not match PersistentVolume node affinity", "node(s) had volume node affinity conflict":
			affinity += n
		default:
			return false
		}
	}
	return shortage == 1 && affinity == nodes-1
}
