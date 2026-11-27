package argojob

import (
	"fmt"
	"github.com/oberthci/oberth/internal/stateport"
	"runtime"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argowatch"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestPodTombstoneBeforeWorkflowNode(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	empty := w.DeepCopy()
	empty.Status.Nodes = wf.Nodes{}
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: empty})
	p := ownedTimingPod(w)
	p.CreationTimestamp = meta.NewTime(at)
	p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: meta.NewTime(at), FinishedAt: meta.NewTime(at.Add(time.Second))}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 2, At: at.Add(time.Second), Healthy: true, Synced: true, Deleted: true, Object: p})
	owner := e.timings.owners[tr.binding.Workflow.Name]
	for _, pending := range owner.pendingPods {
		if pending.event.Object != nil {
			t.Fatal("pending receipt retained the native object")
		}
	}
	p = nil
	runtime.GC() // The observer queue has not run, and the Pod is gone.
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 3, At: at.Add(2 * time.Second), Healthy: true, Synced: true, Object: w})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	value := m.writes[len(m.writes)-1].Steps["build"]
	if len(value.Attempts) == 0 || value.Attempts[0].PodCreated == nil || len(value.Attempts[0].Containers) == 0 || value.Attempts[0].Containers[0].Finished == nil {
		t.Fatalf("accepted owned tombstone discarded before Workflow node arrived: %+v", value)
	}
}

func TestPendingPodTimingSharesRunBudget(t *testing.T) {
	e, tr, _, w := timingFixture(t)
	owner := e.timings.owners[tr.binding.Workflow.Name]
	for i := range stateport.NativeTimingKeys {
		owner.steps[fmt.Sprint(i)] = owner.workflow.Clone()
	}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 1, At: e.config.Now(), Healthy: true, Synced: true, Deleted: true, Object: ownedTimingPod(w)})
	if len(owner.pendingPods) != 0 || owner.workflow.Omitted.Attempts != 1 {
		t.Fatal("pending receipt escaped shared budget or hid omission", owner.workflow.Omitted)
	}
}
