package argoworkflow

import (
	"fmt"
	"github.com/oberthci/oberth/internal/admissioncontract"
	core "k8s.io/api/core/v1"
	resources "k8s.io/component-helpers/resource"
)

// Warn after defaults/reference expansion, before native delivery adds containers.
// Advisories never change the workload or admission.
func (g *graph) resourceWarnings(largest core.ResourceList) {
	for _, n := range g.nodes {
		requests := resources.PodRequests(templateRequestPod(n), resources.PodResourcesOptions{})
		for _, name := range []core.ResourceName{core.ResourceCPU, core.ResourceMemory} {
			request := requests[name]
			alloc := largest[name]
			if alloc.Sign() <= 0 || request.Sign() <= 0 {
				continue
			}
			threshold := request.DeepCopy()
			threshold.Add(request)
			threshold.Add(request)
			threshold.Add(request)
			if threshold.Cmp(alloc) <= 0 {
				continue
			}
			label := string(name)
			if name == core.ResourceCPU {
				label = "CPU"
			}
			share := 100 * request.AsApproximateFloat64() / alloc.AsApproximateFloat64()
			percent := fmt.Sprintf("%.3g", share)
			if share >= 100 {
				percent = fmt.Sprintf("%.0f", share)
			}
			g.findings = append(g.findings, admissioncontract.Finding{Advisory: true, Path: n.path, Code: "large_request",
				Reason: fmt.Sprintf("requests %s %s; %s%% of largest node", request.String(), label, percent),
				Remedy: "lower the request or run fewer steps at once"})
		}
	}
}
func templateRequestPod(n *node) *core.Pod {
	pod := &core.Pod{}
	for _, c := range containers(n.template) {
		if c.main {
			pod.Spec.Containers = append(pod.Spec.Containers, *c.container.DeepCopy())
		}
	}
	for _, c := range n.template.InitContainers {
		pod.Spec.InitContainers = append(pod.Spec.InitContainers, *c.Container.DeepCopy())
	}
	for _, c := range n.template.Sidecars {
		pod.Spec.Containers = append(pod.Spec.Containers, *c.Container.DeepCopy())
	}
	return pod
}
