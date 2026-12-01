package argojob

import (
	"context"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
	core "k8s.io/api/core/v1"
	"slices"
)

// Every physical Pod of a source consumer must complete the existing verified
// source delivery before main can run. Its durable receipts retain even an
// execution the native observer missed. Cache observations alone cannot prove
// that the first Pod was observed rather than an already-created replacement.
func podContinuity(in projectionInput, n wf.NodeStatus, p *core.Pod) bool {
	if !podProofAvailable(in, n, p) {
		return false
	}
	delivered := false
	for _, r := range in.infrastructure {
		if !matchesDeliveryNode(r, in, n) || r.Kind != "source" {
			continue
		}
		if r.Uncertain || r.PodUID != string(p.UID) || r.PodRestarts != 0 {
			return false
		}
		delivered = delivered || r.Delivered
	}
	return delivered
}

func podProofAvailable(in projectionInput, n wf.NodeStatus, p *core.Pod) bool {
	if !in.assistArmed || in.deliveryEvidenceUnavailable || in.w.Status.OffloadNodeStatusVersion != "" || p == nil || n.FailedPodRestarts != 0 {
		return false
	}
	template := nodeTemplate(in.w, n, admissioncontract.MaxNestingDepth)
	if template == nil || !slices.ContainsFunc(template.Inputs.Artifacts, func(a wf.Artifact) bool {
		return !a.Optional && a.Plugin != nil && a.Plugin.Name == "oberth"
	}) {
		return false
	}
	return true
}

func armedPlan(plan admissioncontract.Plan) bool {
	return slices.ContainsFunc(plan.Entries, func(e admissioncontract.PlanEntry) bool { return e.HoldArmed })
}

// Continuity is derived from this observation, after every retained node has
// joined it. Historical native facts survive; historical positive proof does not.
func refreshPodContinuity(nodes []stateport.Node, in projectionInput) {
	for i := range nodes {
		node := &nodes[i]
		node.PodContinuity = false
		if in.w == nil {
			continue
		}
		status, present := in.w.Status.Nodes[node.NodeID]
		if !present {
			continue
		}
		pod := boundPod(in.w, status, in.pods)
		if pod == nil || node.PodUID != string(pod.UID) || node.Path != in.paths[node.NodeID].name {
			continue
		}
		node.PodContinuity = podContinuity(in, status, pod)
	}
}

// A frozen verdict does not freeze proof. Retry delivery needs no new native
// read, but without current native inputs its continuity decision is unknown.
func (e *Executor) finishContinuity(ctx context.Context, t *tracking, final Observation, w *wf.Workflow) Observation {
	final.Nodes = slices.Clone(final.Nodes)
	in := projectionInput{assistArmed: true, runID: t.binding.RunID, w: w, deliveryEvidenceUnavailable: true}
	if w != nil {
		in.paths = indexPaths(w)
		in.pods = e.config.Cache.Pods(w.Name)
	}
	if e.config.Infrastructure != nil {
		var err error
		in.infrastructure, err = e.config.Infrastructure.Deliveries(ctx, t.binding.RunID)
		in.deliveryEvidenceUnavailable = err != nil
	}
	refreshPodContinuity(final.Nodes, in)
	return final
}
