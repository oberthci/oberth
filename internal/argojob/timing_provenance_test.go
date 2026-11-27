package argojob

import (
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func ownedTimingPod(w *wf.Workflow) *core.Pod {
	return &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: w.Namespace, UID: "one", Labels: map[string]string{"workflows.argoproj.io/workflow": w.Name}, Annotations: map[string]string{"workflows.argoproj.io/node-id": "n", "workflows.argoproj.io/node-name": w.Name + ".build"}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}}
}

func TestNativeTimingContainerSetNeverProvesDependentCommand(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	w.Spec.Templates[0] = wf.Template{Name: "build", ContainerSet: &wf.ContainerSetTemplate{Containers: []wf.ContainerNode{{Container: core.Container{Name: "a"}}, {Container: core.Container{Name: "b"}, Dependencies: []string{"a"}}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	pod := ownedTimingPod(w)
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "a", State: core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ContainerCreating"}}}, {Name: "b", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(at)}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 2, At: at, Healthy: true, Synced: true, Object: pod})
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 1, FinishedAt: meta.NewTime(at.Add(time.Second))}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 3, At: at.Add(time.Second), Healthy: true, Synced: true, Object: pod})
	// An emissary inner retry leaves UID/restart and container lifetime unchanged.
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 4, At: at.Add(2 * time.Second), Healthy: true, Synced: true, Object: pod.DeepCopy()})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	for _, container := range m.writes[len(m.writes)-1].Steps["build"].Attempts[0].Containers {
		if container.CommandStarted != nil || container.CommandFinished != nil {
			t.Fatal("dependent container lifetime proved authored execution", container)
		}
		if container.Name == "b" && (container.Started == nil || container.Finished != nil) {
			t.Fatal("dependent container lost its distinct lifetime", container)
		}
	}
}

func TestNativeTimingReplacementAndReversedClocksStaySeparate(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	pod := ownedTimingPod(w)
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: meta.NewTime(at.Add(time.Second)), FinishedAt: meta.NewTime(at)}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 2, At: at, Healthy: true, Synced: true, Object: pod})
	pod.UID = "two"
	pod.Status.ContainerStatuses = nil
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 3, At: at.Add(time.Second), Healthy: true, Synced: true, Object: pod})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	attempts := m.writes[len(m.writes)-1].Steps["build"].Attempts
	if len(attempts) != 2 || !attempts[0].Containers[0].Inconsistent || attempts[1].Containers[0].Started != nil {
		t.Fatal("replacement borrowed endpoints or reversed clocks became a duration", attempts)
	}
}

func TestNativeTimingNonPodKeepsOnlyControllerMilestones(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	node := w.Status.Nodes["n"]
	node.Type, node.Phase = wf.NodeTypeSuspend, wf.NodeSucceeded
	node.StartedAt, node.FinishedAt = meta.NewTime(at), meta.NewTime(at.Add(time.Second))
	w.Status.Nodes["n"] = node
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	a := m.writes[len(m.writes)-1].Steps["build"].Attempts[0]
	if a.ControllerStarted == nil || a.ControllerFinished == nil || a.PodCreated != nil || len(a.Containers) != 0 {
		t.Fatal("non-Pod step acquired container timing", a)
	}
}
