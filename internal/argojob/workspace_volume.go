package argojob

import (
	"cmp"
	"context"
	"fmt"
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
	return c != nil && (schedulingResource(c.Message) != "node" || strings.Contains(strings.ToLower(c.Message), "volume") && strings.Contains(strings.ToLower(c.Message), "node affinity"))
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
		selector, err := nodeaffinity.NewNodeSelector(pv.Spec.NodeAffinity.Required)
		if err != nil {
			continue
		}
		capacity := volumeNodeCapacity(selector, in.nodes, requests)
		if len(capacity) == 0 {
			continue
		}
		var lines []string
		for _, v := range capacity {
			lines = append(lines, fmt.Sprintf("Volume %s is %s", pv.Name, v.PinDetail()))
		}
		detail := strings.Join(lines, "\n") + "\n" + d.detail
		fact := nativeDiagnostic(reasonNode, detail, "pod")
		fact.VolumeCapacity = capacity
		reason, _ := stepmodel.VolumeWait(fact)
		if reason == "" {
			continue
		}
		d.fact, d.reason = fact, reason
		d.detail = detail
		d.fact.ResourceWait = resourceWaitFact(p, reasonNode)
		return d
	}
	return d
}

func volumeNodeCapacity(selector *nodeaffinity.NodeSelector, nodes []*core.Node, requests core.ResourceList) []stepmodel.VolumeCapacity {
	var result []stepmodel.VolumeCapacity
	for _, n := range nodes {
		if !selector.Match(n) {
			continue
		}
		tooSmall := false
		for _, name := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
			request := requests[name]
			if request.Sign() <= 0 {
				continue
			}
			alloc, known := n.Status.Allocatable[name]
			if !known {
				return nil
			}
			if request.Cmp(alloc) <= 0 {
				continue
			}
			tooSmall = true
			result = append(result, stepmodel.VolumeCapacity{Node: n.Name, Resource: string(name), Request: request.String(), Allocatable: alloc.String()})
		}
		if !tooSmall {
			return nil
		}
	}
	slices.SortStableFunc(result, func(a, b stepmodel.VolumeCapacity) int { return cmp.Compare(a.Node, b.Node) })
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
