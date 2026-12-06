package argojob

import (
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
)

// Cache snapshots can recover positive native milestones, but never restore
// ordered source continuity or append a cause interval after a missed edge.
func (e *Executor) timingSnapshot(tracking *tracking, workflow *wf.Workflow, pods []*core.Pod) {
	if e.config.Timing == nil {
		return
	}
	r := e.timings
	r.mu.Lock()
	defer r.mu.Unlock()
	owner := r.owners[tracking.binding.Workflow.Name]
	if owner == nil || owner.owner != e || owner.sealed {
		return
	}
	event := argowatch.NativeObservation{Source: "workflow", At: e.config.Now().UTC(), Object: workflow}
	owner.object(event)
	event.Source = "pod"
	for _, pod := range pods {
		event.Object = pod
		owner.object(event)
	}
	// An output can arrive before its independently watched Pod identity.
	event.Source = "workflow"
	owner.snapshotCPU(workflow, event)
}
