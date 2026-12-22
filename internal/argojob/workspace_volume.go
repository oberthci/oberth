package argojob

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	resources "k8s.io/component-helpers/resource"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
)

// Read topology only for a scheduler-reported placement wait. Failure
// to read evidence leaves the scheduler's complete message available.
func (e *Executor) workspaceVolumeEvidence(ctx context.Context, in *Projection) {
	if e.config.VolumeClaims == nil || e.config.Volumes == nil {
		return
	}
	for _, pod := range in.Pods {
		if !volumeAffinityWait(pod) || !controlledBy(in.Workflow, pod) {
			continue
		}
		for _, v := range pod.Spec.Volumes {
			if v.PersistentVolumeClaim == nil {
				continue
			}
			name := v.PersistentVolumeClaim.ClaimName
			if _, ok := in.WorkspaceVolumes[name]; ok {
				continue
			}
			if in.WorkspaceVolumes == nil {
				in.WorkspaceVolumes = map[string]*core.PersistentVolume{}
			}
			in.WorkspaceVolumes[name] = e.boundWorkspaceVolume(ctx, name)
		}
	}
	e.workspaceVolumeNodes(in)
}

func (e *Executor) workspaceVolumeNodes(in *Projection) {
	if len(in.WorkspaceVolumes) > 0 {
		if capacity, ok := e.config.Cache.(interface {
			ResourceSnapshot() argowatch.ResourceCapacity
		}); ok {
			in.Nodes = capacity.ResourceSnapshot().Nodes
		}
	}
}

func volumeAffinityWait(p *core.Pod) bool {
	if p == nil || p.Status.Phase != core.PodPending || podStarted(p) {
		return false
	}
	c := unschedulableCondition(p)
	if c == nil {
		return false
	}
	message := strings.ToLower(c.Message)
	return strings.Contains(message, "insufficient ") || strings.Contains(message, "volume") && strings.Contains(message, "node affinity")
}

func workspaceVolumeDiagnosis(d diagnosis, in projectionInput, p *core.Pod) diagnosis {
	if d.reason != reasonNode && !stepmodel.ResourceWait(d.reason) || !volumeAffinityWait(p) {
		return d
	}
	requests := resources.PodRequests(p, resources.PodResourcesOptions{})
	for _, v := range p.Spec.Volumes {
		if v.PersistentVolumeClaim == nil {
			continue
		}
		pv := in.workspaceVolumes[v.PersistentVolumeClaim.ClaimName]
		if pv == nil || pv.Spec.NodeAffinity == nil || pv.Spec.NodeAffinity.Required == nil {
			continue
		}
		capacity := volumeNodeCapacity(pv.Spec.NodeAffinity.Required, in.nodes, requests, schedulingResource(unschedulableCondition(p).Message))
		if len(capacity) > 0 {
			return pinnedDiagnosis(d, p, pv.Name, capacity)
		}
	}
	return d
}

func pinnedDiagnosis(d diagnosis, p *core.Pod, volume string, capacity []stepmodel.VolumeCapacity) diagnosis {
	var lines []string
	for _, v := range capacity {
		lines = append(lines, fmt.Sprintf("Volume %s is %s", volume, v.PinDetail()))
	}
	detail := strings.Join(lines, "\n") + "\n" + d.detail
	fact := nativeDiagnostic(reasonNode, detail, "pod")
	fact.VolumeCapacity = capacity
	reason, _ := stepmodel.VolumeWait(fact)
	if reason == "" {
		return d
	}
	d.fact, d.reason = fact, reason
	d.detail = detail
	d.fact.ResourceWait = resourceWaitFact(p, reasonNode)
	return d
}

func volumeNodeCapacity(required *core.NodeSelector, nodes []*core.Node, requests core.ResourceList, shortage string) []stepmodel.VolumeCapacity {
	selector, err := nodeaffinity.NewNodeSelector(required)
	if err != nil {
		return nil
	}
	var result []stepmodel.VolumeCapacity
	var matched []*core.Node
	for _, n := range nodes {
		if selector.Match(n) {
			matched = append(matched, n)
		}
	}
	for _, n := range matched {
		deficits := nodeShortfalls(n, requests)
		if len(deficits) == 0 {
			if len(matched) == 1 {
				return pinnedAtCapacity(n, requests, shortage)
			}
			return nil
		}
		result = append(result, deficits...)
	}
	slices.SortStableFunc(result, func(a, b stepmodel.VolumeCapacity) int { return cmp.Compare(a.Node, b.Node) })
	return result
}

// At exact capacity, an Insufficient event establishes a current shortage.
// It does not establish how much of the node other Pods occupy.
func pinnedAtCapacity(n *core.Node, requests core.ResourceList, shortage string) []stepmodel.VolumeCapacity {
	name := core.ResourceName(shortage)
	request := requests[name]
	if request.Sign() <= 0 || request.Cmp(n.Status.Allocatable[name]) != 0 {
		return nil
	}
	return []stepmodel.VolumeCapacity{{Node: n.Name, Resource: shortage, Request: request.String(), Allocatable: request.String()}}
}

func nodeShortfalls(n *core.Node, requests core.ResourceList) []stepmodel.VolumeCapacity {
	var result []stepmodel.VolumeCapacity
	for _, name := range slices.Sorted(maps.Keys(requests)) {
		request := requests[name]
		alloc, known := n.Status.Allocatable[name]
		if known && request.Sign() > 0 && request.Cmp(alloc) > 0 {
			result = append(result, stepmodel.VolumeCapacity{Node: n.Name, Resource: string(name), Request: request.String(), Allocatable: alloc.String()})
		}
	}
	return result
}

func (e *Executor) boundWorkspaceVolume(ctx context.Context, name string) *core.PersistentVolume {
	claim, err := e.config.VolumeClaims.Get(ctx, name, meta.GetOptions{})
	if err != nil || claim == nil || claim.Spec.VolumeName == "" {
		return nil
	}
	volume, err := e.config.Volumes.Get(ctx, claim.Spec.VolumeName, meta.GetOptions{})
	if err != nil || volume == nil {
		return nil
	}
	ref := volume.Spec.ClaimRef
	if ref == nil || ref.Name != claim.Name || ref.Namespace != claim.Namespace || ref.UID != claim.UID {
		return nil
	}
	return volume
}
