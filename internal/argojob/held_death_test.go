package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Exercise the armed publisher's evidence write, not just the pure projection.
func TestHeldDeathFinishesWithNativeEvidence(t *testing.T) {
	t.Parallel()
	for _, death := range []string{"oom", "eviction", "deleted", "node gone", "helper exit", "deadline"} {
		for _, order := range []string{"pod first", "pod before node", "receipt first", "restart", "stuck", "cancel"} {
			if order == "stuck" && death != "oom" {
				continue
			}
			t.Run(death+"/"+order, func(t *testing.T) {
				t.Parallel()
				checkHeldDeath(t, death, order)
			})
		}
	}
}

type heldDeathFixture struct {
	s        *store.Store
	path     string
	c        argojob.Config
	b        nativebinding.RunBinding
	w        *wf.Workflow
	n        wf.NodeStatus
	pod      *core.Pod
	receipt  *wf.Outputs
	e        *argojob.Executor
	svc      *service.Service
	finished int
}

func newHeldDeathFixture(t *testing.T) *heldDeathFixture {
	t.Helper()
	p, _, native := fixture(t, nativebinding.Preparation{Assist: true, HelperImage: "example.test/helper:1"})
	f := &heldDeathFixture{path: compositionBaseline.Path(t)}
	var err error
	f.s, err = store.Open(t.Context(), f.path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	t.Cleanup(func() { compositionOK(t, f.s.Close()) })
	registerCompositionRepository(t, f.s, p.View().Repository)
	request := requestForProgress()
	request.Assist = new(true)
	_, err = f.s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: request.Repo, Actor: request.Actor, Runs: []stateport.Acceptance{{Request: request, Prepared: p}}})
	compositionOK(t, err)
	f.c = argojob.Config{Workflows: native, Runs: f.s, Progress: f.s, Now: compositionClock}
	f.b, err = newTestExecutor(t, f.c).Create(t.Context(), p)
	compositionOK(t, err)
	f.w = native.Object
	f.n = nativeNode("held", "", wf.NodeRunning, 100)
	f.n.Name, f.n.FinishedAt = f.w.Name, meta.Time{}
	f.w.Status.Phase, f.w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{f.n.ID: f.n}
	f.pod = nativePod(f.w, f.n, 137)
	f.pod.Status.Phase = core.PodRunning
	f.pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	f.c.Cache = &fake.Cache{WorkflowObject: f.w, PodObjects: []*core.Pod{f.pod}}
	f.c.Pods = &fake.Pods{Object: f.pod, ExecFunc: func(_ context.Context, q argojob.ExecRequest) error {
		_, err := fmt.Fprintln(q.Err, `oberth-hold: {"t":"held","generation":1,"original_exit":2,"heldSince":"2026-01-01T00:00:00Z","offered_at":"2026-01-01T00:00:00Z","ttl":1200,"remaining_ms":60000}`)
		return err
	}}
	f.svc = conditionalService(t, f.s, f.s)
	f.c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		f.finished++
		return f.svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure, Diagnostic: o.Diagnostic})
	}}
	f.recover(t)
	f.e.ProcessForTest(t.Context(), f.w.Name)
	nodes, err := f.s.Nodes(t.Context(), f.b.RunID)
	compositionOK(t, err)
	if len(nodes) != 1 || nodes[0].Status != stepmodel.StepRunning || nodes[0].Exit != nil {
		t.Fatal("live hold changed native evidence", nodes)
	}
	f.receipt = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(fmt.Sprintf(`{"pod_uid":%q,"generation":1,"original_exit":2}`, f.pod.UID))}}}
	return f
}

func (f *heldDeathFixture) recover(t *testing.T) {
	t.Helper()
	f.e = newTestExecutor(t, f.c)
	compositionOK(t, f.e.RecoverChildrenForTest(t.Context()))
}

func (f *heldDeathFixture) reopen(t *testing.T) {
	t.Helper()
	compositionOK(t, f.svc.Shutdown(t.Context()))
	compositionOK(t, f.s.Close())
	var err error
	f.s, err = store.Open(t.Context(), f.path, store.DefaultOptions(compositionClock))
	compositionOK(t, err)
	f.c.Runs, f.c.Progress = f.s, f.s
	f.svc = conditionalService(t, f.s, f.s)
	f.recover(t)
}

func (f *heldDeathFixture) seedStuckRelease(t *testing.T) {
	t.Helper()
	// Produced by the v0.30.51 heldCommandDiagnosis/keepDiagnosis implementations:
	// SaveProgress succeeded, then publish refused native exit 137 -> command exit 2.
	body, err := os.ReadFile("testdata/held-oom-v03051-steps.json")
	compositionOK(t, err)
	var steps []stepmodel.RunStep
	compositionOK(t, json.Unmarshal(body, &steps))
	compositionOK(t, f.s.SaveProgress(t.Context(), f.b.RunID, stateport.Progress{Steps: steps}))
}

func (f *heldDeathFixture) startDeath(t *testing.T, death, order string) string {
	t.Helper()
	f.n.Phase, f.n.FinishedAt = wf.NodeFailed, meta.NewTime(time.Unix(110, 0))
	want := heldDeathSnapshot(death, &f.n, f.pod)
	if order == "receipt first" {
		// Node output arrives while the Pod informer has no termination yet.
		f.n.Outputs = f.receipt
		f.pod.Status.Reason, f.pod.Status.ContainerStatuses = "", nil
	}
	if order == "pod before node" {
		f.n.Phase, f.n.FinishedAt = wf.NodeRunning, meta.Time{}
	}
	f.w.Status.Nodes[f.n.ID] = f.n
	f.e.ProcessForTest(t.Context(), f.w.Name)
	if order == "receipt first" {
		nodes, err := f.s.Nodes(t.Context(), f.b.RunID)
		compositionOK(t, err)
		if nodes[0].Exit != nil {
			t.Fatal("command receipt claimed the container exit", nodes)
		}
	}
	return want
}

func checkHeldDeath(t *testing.T, death, order string) {
	t.Helper()
	f := newHeldDeathFixture(t)
	want := f.startDeath(t, death, order)
	if order == "stuck" {
		f.seedStuckRelease(t)
	}
	if order == "restart" || order == "stuck" || order == "cancel" {
		f.reopen(t)
	}
	if order == "cancel" {
		r, err := f.s.Run(t.Context(), f.b.RunID)
		compositionOK(t, err)
		_, err = f.s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: r.ID, Revision: r.Revision})
		compositionOK(t, err)
		f.w.Spec.Shutdown, f.n.Message = wf.ShutdownStrategyTerminate, "Stopped with strategy 'Terminate'"
	}
	f.n.Phase, f.n.FinishedAt = wf.NodeFailed, meta.NewTime(time.Unix(110, 0))
	_ = heldDeathSnapshot(death, &f.n, f.pod)
	f.receipt.ExitCode, f.n.Outputs = new("137"), f.receipt
	f.w.Status.Phase, f.w.Status.Nodes[f.n.ID] = wf.WorkflowFailed, f.n
	if death == "deleted" || death == "node gone" {
		f.c.Cache.(*fake.Cache).PodObjects = nil
	}
	f.e.ProcessForTest(t.Context(), f.w.Name)
	wantStatus := stepmodel.RunFailed
	if order == "cancel" {
		wantStatus = stepmodel.RunCancelled
	}
	f.assertFinished(t, wantStatus, want)
	// Collection cannot revive the run or replace its durable native exit.
	f.c.Cache.(*fake.Cache).PodObjects = nil
	f.n.Outputs = nil
	f.w.Status.Nodes[f.n.ID] = f.n
	f.e.ProcessForTest(t.Context(), f.w.Name)
	f.assertFinished(t, wantStatus, want)
}

func (f *heldDeathFixture) assertFinished(t *testing.T, wantStatus stepmodel.RunStatus, want string) {
	t.Helper()
	r, err := f.s.Run(t.Context(), f.b.RunID)
	compositionOK(t, err)
	if f.finished != 1 || r.Status != wantStatus {
		t.Fatalf("next observation did not finish: callbacks=%d status=%s", f.finished, r.Status)
	}
	if wantStatus == stepmodel.RunFailed && r.DisplayReason != want {
		t.Fatal("run reason disagrees with step", r.DisplayReason, want)
	}
	steps, err := f.s.Steps(t.Context(), f.b.RunID)
	compositionOK(t, err)
	if steps[0].Status != stepmodel.StepFailed || steps[0].DisplayReason != want || len(want) > 40 {
		t.Fatalf("wrong death diagnosis: %+v; want %q", steps[0], want)
	}
	assertOriginalHeldFailure(t, steps[0].Diagnostic)
	nodes, err := f.s.Nodes(t.Context(), f.b.RunID)
	compositionOK(t, err)
	assertHeldNativeExit(t, nodes[0].Exit, want != "Pod evicted" && f.n.Message != "Step exceeded its deadline")
	t.Logf("run=%s reason=%q original command=2", r.Status, steps[0].DisplayReason)
}

func assertOriginalHeldFailure(t *testing.T, d *stepmodel.NativeDiagnostic) {
	t.Helper()
	if d == nil {
		t.Fatal("original command failure disappeared")
	}
	for _, fact := range d.FailureFacts {
		if fact.IsHoldEnding() && fact.ExitCode != nil && *fact.ExitCode == 2 {
			return
		}
	}
	t.Fatal("original command exit lost", d)
}

func assertHeldNativeExit(t *testing.T, exit *int, required bool) {
	t.Helper()
	if required && exit == nil {
		t.Fatal("native container exit disappeared")
	}
	if exit != nil && *exit != 137 {
		t.Fatal("native exit was replaced by command exit", *exit)
	}
}

func heldDeathSnapshot(death string, n *wf.NodeStatus, pod *core.Pod) string {
	pod.Status.Phase = core.PodFailed
	pod.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 137}}}}
	switch death {
	case "oom":
		// The command exited 2 before the hold; the later kill is evidence (#2592).
		pod.Status.ContainerStatuses[0].State.Terminated.Reason = "OOMKilled"
	case "eviction":
		pod.Status.Reason = "Evicted"
		return "Pod evicted"
	case "deadline":
		pod.Status.Reason, n.Message = "DeadlineExceeded", "Step exceeded its deadline"
		return "exited with code 2"
	case "node gone":
		n.Message = "pod failed: node was deleted"
	case "deleted":
		n.Message = "pod deleted"
	}
	return "exited with code 2"
}

func TestHeldReceiptSupersedesStaleStartup(t *testing.T) {
	in := endedHoldInput(t, "hold released")
	in.Pods[0].Status.ContainerStatuses[0].State = core.ContainerState{Waiting: &core.ContainerStateWaiting{Reason: "ImagePullBackOff"}}
	out := project(t, in)
	if out.Steps[0].DisplayReason != "exited with code 2" || out.Nodes[0].Exit != nil {
		t.Fatal("receipt retained stale startup or invented a native exit", out.Steps[0], out.Nodes[0])
	}
	checkHoldEndingEvidence(t, out, "hold released")
}

func TestLateHeldEvictionReceiptAfterPodCollection(t *testing.T) {
	in := endedHoldInput(t, "hold released")
	in.Pods[0].Status.Reason = "Evicted"
	n := in.Workflow.Status.Nodes["held"]
	receipt := n.Outputs
	n.Outputs = nil
	in.Workflow.Status.Nodes[n.ID] = n
	before := project(t, in)
	in.Previous, in.PreviousNodes, in.Pods = before.Steps, before.Nodes, nil
	n.Outputs = receipt
	in.Workflow.Status.Nodes[n.ID] = n
	after := project(t, in)
	if after.Steps[0].DisplayReason != "Pod evicted" {
		t.Fatal("late receipt hid the retained eviction", after.Steps[0])
	}
	checkHoldEndingEvidence(t, after, "hold released")
}
