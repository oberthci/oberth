package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Production names are long and every step Pod has init containers. Their
// start causes must not push the step receipt over its byte budget.
func TestWatchedRunWithProductionNamesIsComplete(t *testing.T) {
	const (
		run  = "run-0cb07949bc3edcafff60a0ac1593cdd5"
		uid  = "3f0c1a52-6f0e-4a39-9f43-0a4f8e1f7c11"
		path = "[0].unit"
	)
	m := &receiptMemory{}
	at := time.Date(2026, 12, 20, 16, 31, 13, 0, time.UTC)
	now := at
	e := newTestExecutor(t, Config{Now: func() time.Time { return now }, Timing: m})
	t.Cleanup(func() { e.queue.ShutDown(); e.collector.queue.ShutDown() })
	e.track(nativebinding.RunBinding{RunID: "run", Workflow: nativebinding.Object{Name: run, Namespace: "ci", UID: uid}},
		admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: path, Name: "unit"}}}, trackingSeed{})
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: run, Namespace: "ci", UID: uid}, Spec: wf.WorkflowSpec{Entrypoint: "main", Templates: []wf.Template{
		{Name: "main", Steps: []wf.ParallelSteps{{Steps: []wf.WorkflowStep{{Name: "unit", Template: "unit"}}}}}, {Name: "unit", Container: &core.Container{}}}},
		Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, Nodes: wf.Nodes{
			run:                 {ID: run, Name: run, Type: wf.NodeTypeSteps, Phase: wf.NodeRunning, TemplateName: "main", Children: []string{run + "-1"}},
			run + "-1":          {ID: run + "-1", Name: run + "[0]", Type: wf.NodeTypeStepGroup, Phase: wf.NodeRunning, BoundaryID: run, Children: []string{run + "-1040622079"}},
			run + "-1040622079": {ID: run + "-1040622079", Name: run + path, DisplayName: "unit", Type: wf.NodeTypePod, Phase: wf.NodePending, BoundaryID: run, TemplateName: "unit"},
		}}}
	pod := endedTimingPod(w, at)
	ended := pod.Status
	pod.Name, pod.UID, pod.Spec.NodeName = run+"-unit-1040622079", "9d1f7a44-0f0a-4f0c-8f1e-5b8f4f1f2a77", "worker-node-one"
	pod.Annotations = map[string]string{"workflows.argoproj.io/node-id": run + "-1040622079", "workflows.argoproj.io/node-name": run + path}
	waiting := core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "PodInitializing"}}
	pod.Status = core.PodStatus{Phase: core.PodPending, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: waiting}}}
	for _, name := range []string{"init", "init-artifact-oberth", "oberth-hold-install"} {
		pod.Status.InitContainerStatuses = append(pod.Status.InitContainerStatuses, core.ContainerStatus{Name: name, State: waiting})
	}
	seq := uint64(0)
	send := func(o argowatch.NativeObservation) {
		seq++
		now = now.Add(1234567891 * time.Nanosecond)
		o.Epoch, o.Sequence, o.At, o.Healthy, o.Synced = 1, seq, now, true, true
		e.timings.receive(o)
	}
	send(argowatch.NativeObservation{Source: "workflow", Object: w.DeepCopy()})
	send(argowatch.NativeObservation{Source: "pod", Object: pod.DeepCopy()})
	for i := range pod.Status.InitContainerStatuses {
		pod.Status.InitContainerStatuses[i].State = core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(now)}}
		send(argowatch.NativeObservation{Source: "pod", Object: pod.DeepCopy()})
		pod.Status.InitContainerStatuses[i].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{FinishedAt: meta.NewTime(now)}}
		send(argowatch.NativeObservation{Source: "pod", Object: pod.DeepCopy()})
	}
	pod.Status = ended
	send(argowatch.NativeObservation{Source: "pod", Object: pod.DeepCopy()})
	send(argowatch.NativeObservation{Source: "workflow", Object: endedTimingWorkflow(w, at)})
	send(argowatch.NativeObservation{Source: "pod", Object: pod.DeepCopy(), Deleted: true})
	now = now.Add(time.Minute)
	if err := e.sealTiming(t.Context(), e.tracked[run]); err != nil {
		t.Fatal(err)
	}
	got := m.writes[len(m.writes)-1]
	step := got.Steps[path]
	if step.Omitted != (stepmodel.NativeOmissions{}) || len(step.Attempts) != 1 || len(step.Causes) < 2 {
		t.Errorf("step receipt lost evidence: omitted=%+v attempts=%d causes=%d", step.Omitted, len(step.Attempts), len(step.Causes))
	}
	if got.Workflow.Incomplete || step.Incomplete {
		t.Errorf("a fully watched run is incomplete: workflow=%+v step sources=%+v gaps=%+v", got.Workflow, step.Sources, step.Gaps)
	}
}
