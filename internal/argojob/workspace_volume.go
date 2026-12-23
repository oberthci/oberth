package argojob

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"strings"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
		if !volumePlacementWait(pod) || !controlledBy(in.Workflow, pod) {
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
			in.WorkspaceVolumes[name], _ = e.readBoundWorkspaceVolume(ctx, name)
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

func volumePlacementWait(p *core.Pod) bool {
	if p == nil || p.Status.Phase != core.PodPending || p.Spec.NodeName != "" || podStarted(p) {
		return false
	}
	return unschedulableCondition(p) != nil
}

func workspaceVolumeDiagnosis(d diagnosis, in projectionInput, p *core.Pod) diagnosis {
	if d.reason != reasonNode && !stepmodel.ResourceWait(d.reason) || !volumePlacementWait(p) {
		return d
	}
	requests := resources.PodRequests(p, resources.PodResourcesOptions{})
	nodes, bindings := boundVolumeNodes(p, in.workspaceVolumes, in.nodes)
	if len(bindings) == 0 {
		return d
	}
	fact := nativeDiagnostic(reasonNode, d.detail, "pod")
	fact.BoundVolumes = bindings
	if reason, detail := stepmodel.VolumeWait(fact); reason != "" {
		d.fact, d.reason, d.detail, d.class = fact, reason, detail+"\n"+d.detail, stepmodel.FailureInfrastructure
		return d
	}
	capacity := volumeNodeCapacity(nodes, requests, unschedulableCondition(p).Message)
	if len(capacity) == 0 {
		return d
	}
	// A single volume node and scheduler-reported shortage identify occupied
	// capacity. Only this run's live assigned Pods can make that wait useful.
	if len(nodes) == 1 && len(nodeShortfalls(nodes[0], requests)) == 0 && !ownRunOnNode(in, nodes[0].Name) {
		for i := range capacity {
			capacity[i].OtherWorkloads = true
		}
		d.class = stepmodel.FailureInfrastructure
	}
	d = pinnedDiagnosis(d, p, bindings, capacity)
	if !slices.ContainsFunc(nodes, func(n *core.Node) bool { return len(nodeShortfalls(n, requests)) == 0 }) {
		d.class = stepmodel.FailureInfrastructure
	}
	return d
}

func ownRunOnNode(in projectionInput, node string) bool {
	return slices.ContainsFunc(in.pods, func(p *core.Pod) bool {
		return p != nil && p.Namespace == in.w.Namespace && controlledBy(in.w, p) && p.Spec.NodeName == node && p.Status.Phase != core.PodSucceeded && p.Status.Phase != core.PodFailed
	})
}

// Intersect every known bound volume's affinity. Unknown bindings or topology
// cannot establish impossibility; known conflicting bindings can do so alone.
func boundVolumeNodes(p *core.Pod, volumes map[string]*core.PersistentVolume, nodes []*core.Node) ([]*core.Node, []stepmodel.BoundVolume) {
	common := slices.Clone(nodes)
	var bindings []stepmodel.BoundVolume
	for _, v := range p.Spec.Volumes {
		if v.PersistentVolumeClaim == nil {
			continue
		}
		pv := volumes[v.PersistentVolumeClaim.ClaimName]
		if pv == nil || pv.Spec.NodeAffinity == nil || pv.Spec.NodeAffinity.Required == nil {
			continue
		}
		selector, err := nodeaffinity.NewNodeSelector(pv.Spec.NodeAffinity.Required)
		if err != nil {
			continue
		}
		binding := stepmodel.BoundVolume{Name: pv.Name}
		for _, n := range nodes {
			if selector.Match(n) {
				binding.Nodes = append(binding.Nodes, n.Name)
			}
		}
		if len(binding.Nodes) == 0 {
			continue
		}
		slices.Sort(binding.Nodes)
		bindings = append(bindings, binding)
		common = slices.DeleteFunc(common, func(n *core.Node) bool { return !selector.Match(n) })
	}
	return common, bindings
}

func pinnedDiagnosis(d diagnosis, p *core.Pod, bindings []stepmodel.BoundVolume, capacity []stepmodel.VolumeCapacity) diagnosis {
	fact := nativeDiagnostic(reasonNode, d.detail, "pod")
	fact.VolumeCapacity, fact.BoundVolumes = capacity, bindings
	reason, detail := stepmodel.VolumeWait(fact)
	if reason == "" {
		return d
	}
	d.fact, d.reason = fact, reason
	d.detail = detail + "\n" + d.detail
	d.fact.ResourceWait = resourceWaitFact(p, reasonNode)
	return d
}

func volumeNodeCapacity(nodes []*core.Node, requests core.ResourceList, message string) []stepmodel.VolumeCapacity {
	var result []stepmodel.VolumeCapacity
	for _, n := range nodes {
		deficits := nodeShortfalls(n, requests)
		if len(deficits) == 0 {
			if len(nodes) == 1 {
				return pinnedShortage(n, requests, message)
			}
			return nil
		}
		result = append(result, deficits...)
	}
	slices.SortStableFunc(result, func(a, b stepmodel.VolumeCapacity) int { return cmp.Compare(a.Node, b.Node) })
	return result
}

// The scheduler's aggregate message does not identify which node is short.
// Compare the Pod's request with the pinned node's allocatable capacity.
func pinnedShortage(n *core.Node, requests core.ResourceList, message string) []stepmodel.VolumeCapacity {
	name := core.ResourceName(schedulingResource(message))
	if name == "node" {
		name = otherPinnedResource(message, requests)
	}
	request := requests[name]
	alloc, known := n.Status.Allocatable[name]
	if !known || request.Sign() <= 0 {
		return nil
	}
	return []stepmodel.VolumeCapacity{{Node: n.Name, Resource: string(name), Request: request.String(), Allocatable: alloc.String()}}
}

// The generic wait distinguishes CPU and memory. A volume pin can also
// explain other resources the scheduler names and the Pod actually requests.
func otherPinnedResource(message string, requests core.ResourceList) core.ResourceName {
	words := strings.Fields(message)
	for i, word := range words {
		if i > 0 && strings.EqualFold(words[i-1], "Insufficient") {
			name := core.ResourceName(strings.TrimRight(word, ",."))
			if _, ok := requests[name]; ok {
				return name
			}
		}
	}
	return ""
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

// Admission needs an unreadable or stale binding to remain a dependency failure;
// the observer withholds a refusal until this same reader confirms the binding.
func (e *Executor) readBoundWorkspaceVolume(ctx context.Context, name string) (*core.PersistentVolume, error) {
	claim, err := e.config.VolumeClaims.Get(ctx, name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if claim == nil {
		return nil, errors.New("claim binding is not verified")
	}
	if claim.Spec.VolumeName == "" {
		return nil, nil
	}
	volume, err := e.config.Volumes.Get(ctx, claim.Spec.VolumeName, meta.GetOptions{})
	if err != nil {
		return nil, err
	}
	if volume == nil {
		return nil, errors.New("volume binding is not verified")
	}
	ref := volume.Spec.ClaimRef
	if ref == nil || ref.Name != claim.Name || ref.Namespace != claim.Namespace || ref.UID != claim.UID {
		return nil, errors.New("volume binding is not verified")
	}
	return volume, nil
}

func volumeStepStatus(phase wf.NodePhase, d diagnosis) stepmodel.StepStatus {
	if phase == wf.NodePending && d.class == stepmodel.FailureInfrastructure && d.fact != nil && len(d.fact.BoundVolumes) > 0 {
		return stepmodel.StepFailed
	}
	return nodeStatus(phase)
}

func finishVolumeRefusal(out *Observation) bool {
	for _, step := range out.Steps {
		if refusedVolumeStep(step) {
			out.Status, out.Reason, out.Detail = stepmodel.RunFailed, step.DisplayReason, step.Detail
			out.Failure = primaryFailure([]projected{{step: step}})
			return true
		}
	}
	return false
}

func (e *Executor) refuseBoundVolumes(ctx context.Context, t *tracking, o Observation) error {
	if t.completed || !slices.ContainsFunc(o.Steps, refusedVolumeStep) {
		return nil
	}
	// Save the deciding facts before shutdown, so startup can finish the refusal
	// even after Argo removes the pending Pod.
	if err := e.saveObservation(ctx, t, o); err != nil {
		return err
	}
	if err := e.Terminate(ctx, t.binding); err != nil {
		return err
	}
	return e.publish(ctx, t, o)
}
