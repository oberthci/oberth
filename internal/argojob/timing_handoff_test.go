package argojob

import (
	"sync"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func TestNativeTimingHandoffRaceKeepsOneOwnerAndDeadline(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	tr.completed, tr.evidenceUntil = true, at.Add(time.Minute)
	e.timingDeadline(tr)
	late := w.DeepCopy()
	node := late.Status.Nodes["n"]
	node.FinishedAt = meta.NewTime(at.Add(time.Second))
	late.Status.Nodes["n"] = node
	var workers sync.WaitGroup
	workers.Go(func() {
		e.collector.track(tr.binding, tr.plan, trackingSeed{completed: true, archiveOnly: true, timingUntil: tr.evidenceUntil})
	})
	workers.Go(func() {
		e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 2, At: at.Add(time.Second), Healthy: true, Synced: true, Object: late})
	})
	workers.Wait()
	before := len(m.writes)
	if err := e.sealTiming(t.Context(), tr); err != nil {
		t.Fatal(err)
	}
	if len(m.writes) != before || e.timings.owners[w.Name].owner != e.collector {
		t.Fatal("retiring owner wrote or discarded transferred facts")
	}
	if err := e.collector.flushTiming(t.Context(), e.collector.tracked[w.Name], true); err != nil {
		t.Fatal(err)
	}
	owner := e.timings.owners[w.Name]
	value := m.writes[len(m.writes)-1].Steps["build"]
	if !owner.until.Equal(tr.evidenceUntil) || value.Attempts[0].ControllerFinished == nil {
		t.Fatal("handoff extended its deadline or lost the concurrent endpoint", value)
	}
}

func TestNativeTimingHeldWrapperOutlivesKnownCommandBoundary(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	pod := ownedTimingPod(w)
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(at)}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 2, At: at, Healthy: true, Synced: true, Object: pod})
	held := at.Add(time.Second)
	e.timingHold(t.Context(), tr, model.LiveHold{HeldNotice: model.HeldNotice{RunID: tr.binding.RunID, Step: "build", NodeID: "n", PodUID: string(pod.UID), HeldSince: held}})
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{StartedAt: meta.NewTime(at), FinishedAt: meta.NewTime(at.Add(time.Minute))}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 3, At: at.Add(time.Minute), Healthy: true, Synced: true, Object: pod})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	container := m.writes[len(m.writes)-1].Steps["build"].Attempts[0].Containers[0]
	if container.CommandStarted != nil || container.CommandFinished == nil || !container.CommandFinished.Equal(held) || container.CommandSource != "held_wrapper_receipt" || container.Finished == nil || !container.Finished.After(held) {
		t.Fatal("wrapper lifetime replaced or fabricated command endpoints", container)
	}
}
