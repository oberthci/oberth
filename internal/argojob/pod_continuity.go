package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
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
