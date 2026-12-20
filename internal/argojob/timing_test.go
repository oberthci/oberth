package argojob

import (
	"context"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argowatch"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type receiptMemory struct {
	writes      []stateport.NativeTimingBatch
	groups      [][]stateport.NativeTimingBatch
	bulkFailure error
	during      func()
	failure     error
}

func (*receiptMemory) TypicalCPU(context.Context, int64, []string) (map[string]float64, error) {
	return nil, nil
}

func (*receiptMemory) NativeTimingPaths(context.Context, string) ([]string, error) { return nil, nil }

func (m *receiptMemory) SaveNativeTiming(_ context.Context, b stateport.NativeTimingBatch) error {
	m.writes = append(m.writes, b)
	if m.during != nil {
		fn := m.during
		m.during = nil
		fn()
	}
	return m.failure
}
func (m *receiptMemory) SaveNativeTimings(ctx context.Context, batches []stateport.NativeTimingBatch) error {
	m.groups = append(m.groups, batches)
	if m.bulkFailure != nil {
		return m.bulkFailure
	}
	for _, batch := range batches {
		if err := m.SaveNativeTiming(ctx, batch); err != nil {
			return err
		}
	}
	return nil
}
func (*receiptMemory) WorkflowTiming(context.Context, string) (stepmodel.NativeTiming, error) {
	return stepmodel.NativeTiming{}, nil
}
func (*receiptMemory) NativeTiming(context.Context, string, []string) (map[string]stepmodel.NativeTiming, error) {
	return map[string]stepmodel.NativeTiming{}, nil
}

func timingFixture(t *testing.T) (*Executor, *tracking, *receiptMemory, *wf.Workflow) {
	t.Helper()
	m := &receiptMemory{}
	e := newTestExecutor(t, Config{Now: func() time.Time { return time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC) }, Timing: m})
	t.Cleanup(func() { e.queue.ShutDown(); e.collector.queue.ShutDown() })
	b := nativebinding.RunBinding{RunID: "run", Workflow: nativebinding.Object{Name: "workflow", Namespace: "ci", UID: "own"}}
	plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", Name: "build"}}}
	e.track(b, plan, trackingSeed{})
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "workflow", Namespace: "ci", UID: "own"}, Spec: wf.WorkflowSpec{Templates: []wf.Template{{Name: "build", Container: &core.Container{Name: "main"}}}}, Status: wf.WorkflowStatus{Nodes: wf.Nodes{"n": {ID: "n", Name: "workflow.build", TemplateName: "build", Type: wf.NodeTypePod, Phase: wf.NodePending}}}}
	return e, e.tracked["workflow"], m, w
}

func TestNativeTimingMilestonesDoNotInferCommandEndpoints(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	p := &core.Pod{ObjectMeta: meta.ObjectMeta{Name: "pod", Namespace: "ci", UID: "pod-one", CreationTimestamp: meta.NewTime(at), Labels: map[string]string{"workflows.argoproj.io/workflow": "workflow"}, Annotations: map[string]string{"workflows.argoproj.io/node-id": "n", "workflows.argoproj.io/node-name": "workflow.build"}, OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}}}, Spec: core.PodSpec{NodeName: "assigned"}, Status: core.PodStatus{ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{StartedAt: meta.NewTime(at.Add(time.Second))}}}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 2, At: at.Add(2 * time.Second), Healthy: true, Synced: true, Object: p})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	value := m.writes[len(m.writes)-1].Steps["build"]
	if len(value.Attempts) != 1 {
		t.Fatal("attempt identity lost", value)
	}
	a := value.Attempts[0]
	if a.PodCreated == nil || a.PodScheduled != nil || len(a.Containers) != 1 || a.Containers[0].Started == nil || a.Containers[0].CommandStarted != nil || a.Containers[0].CommandFinished != nil {
		t.Fatal("unproved milestone", a)
	}
	count := len(m.writes)
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 3, At: at.Add(3 * time.Second), Healthy: true, Synced: true, Object: p.DeepCopy()})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	if len(m.writes) != count {
		t.Fatal("duplicate observation extended receipt")
	}
}

func TestNativeTimingCommitKeepsConcurrentSourceBreak(t *testing.T) {
	e, tr, m, w := timingFixture(t)
	at := time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	m.during = func() {
		e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 2, Sequence: 2, At: at.Add(time.Second)})
	}
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	if len(m.writes) != 2 || len(m.writes[1].Steps["build"].Gaps) == 0 {
		t.Fatal("commit acknowledged an uncommitted break", m.writes)
	}
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 2, Sequence: 3, At: at.Add(2 * time.Second), Healthy: true, Synced: true})
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	last := m.writes[len(m.writes)-1].Steps["build"]
	for _, c := range last.Sources {
		if c.Source == "workflow" && c.Healthy {
			t.Fatal("sync without object reobservation restored continuity", last)
		}
	}
}

func TestFinishedTimingCoverageTracksObservationGaps(t *testing.T) {
	for _, mode := range []string{"complete", "watch gap", "already running"} {
		t.Run(mode, func(t *testing.T) { checkFinishedTimingCoverage(t, mode) })
	}
}

func checkFinishedTimingCoverage(t *testing.T, mode string) {
	t.Helper()
	e, tr, m, w := timingFixture(t)
	at := e.config.Now()
	if mode == "already running" {
		node := w.Status.Nodes["n"]
		node.Phase, node.StartedAt = wf.NodeRunning, meta.NewTime(at.Add(-time.Second))
		w.Status.Nodes["n"] = node
	}
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 1, Sequence: 1, At: at, Healthy: true, Synced: true, Object: w})
	if mode == "watch gap" {
		e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 2, Sequence: 2, At: at.Add(time.Second)})
	}
	node := w.Status.Nodes["n"]
	if node.StartedAt.IsZero() {
		node.StartedAt = meta.NewTime(at)
	}
	node.FinishedAt, node.Phase = meta.NewTime(at.Add(2*time.Second)), wf.NodeSucceeded
	w.Status.Nodes["n"] = node
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowSucceeded, node.FinishedAt
	pod := &core.Pod{ObjectMeta: meta.ObjectMeta{
		Name: "pod", Namespace: w.Namespace, UID: "pod-one", CreationTimestamp: meta.NewTime(at),
		Labels:          map[string]string{"workflows.argoproj.io/workflow": w.Name},
		Annotations:     map[string]string{"workflows.argoproj.io/node-id": "n", "workflows.argoproj.io/node-name": node.Name},
		OwnerReferences: []meta.OwnerReference{{APIVersion: "argoproj.io/v1alpha1", Kind: "Workflow", Name: w.Name, UID: w.UID, Controller: new(true)}},
	}, Status: core.PodStatus{Phase: core.PodSucceeded, ContainerStatuses: []core.ContainerStatus{{Name: "main", State: core.ContainerState{
		Terminated: &core.ContainerStateTerminated{StartedAt: node.StartedAt, FinishedAt: node.FinishedAt},
	}}}}}
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 3, At: node.FinishedAt.Time, Healthy: true, Synced: true, Object: pod})
	e.timings.receive(argowatch.NativeObservation{Source: "workflow", Epoch: 2, Sequence: 4, At: node.FinishedAt.Time, Healthy: true, Synced: true, Object: w})
	e.config.Now = func() time.Time { return node.FinishedAt.Add(time.Second) }
	if err := e.flushTiming(t.Context(), tr, true); err != nil {
		t.Fatal(err)
	}
	checkTimingCoverage(t, m.writes[len(m.writes)-1], mode)
	e.timings.receive(argowatch.NativeObservation{Source: "pod", Epoch: 1, Sequence: 5, At: e.config.Now(), Healthy: true, Synced: true, Object: pod, Deleted: true})
	if err := e.sealTiming(t.Context(), tr); err != nil {
		t.Fatal(err)
	}
	got := m.writes[len(m.writes)-1].Workflow
	if got.Incomplete != (mode != "complete") {
		t.Fatalf("Pod removal changed workflow coverage: %+v", got)
	}
	if mode == "already running" && !slices.ContainsFunc(got.Gaps, func(g stepmodel.NativeObservationGap) bool { return g.Source == "workflow" && g.Until != nil }) {
		t.Fatalf("Pod removal lost the initial workflow gap: %+v", got)
	}
}

func checkTimingCoverage(t *testing.T, got stateport.NativeTimingBatch, mode string) {
	t.Helper()
	if got.Workflow.Incomplete != (mode != "complete") || got.Steps["build"].Incomplete != (mode == "watch gap") {
		t.Fatalf("coverage: workflow=%+v step=%+v", got.Workflow, got.Steps["build"])
	}
}

func TestTimingObservedDoesNotAllocate(t *testing.T) {
	e, tr, _, _ := timingFixture(t)
	owner := e.timings.owners[tr.binding.Workflow.Name]
	value := stepmodel.NativeTiming{Cutoff: new(e.config.Now()), Sources: []stepmodel.NativeCoverage{{Source: "workflow"}}}
	owner.workflow, owner.finished = value, true
	owner.setRow("build", value)
	owner.dirty["build"] = true
	if allocs := testing.AllocsPerRun(100, func() {
		if !owner.observed() {
			t.Fatal("complete timing reported as incomplete")
		}
	}); allocs != 0 {
		t.Fatalf("observed allocated %g times per call", allocs)
	}
}
