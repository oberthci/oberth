package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

func TestHoldPauseKeepsFirstMemberThroughConflictingSnapshots(t *testing.T) {
	for _, order := range []string{"together", "pod first", "node first"} {
		t.Run(order, func(t *testing.T) { checkFirstPauseConflict(t, order) })
	}
}

func checkFirstPauseConflict(t *testing.T, order string) {
	t.Helper()
	f := liveResume(t)
	f.pods.ExecFunc = actionableTransport(f, 1)
	listener := &pauseListener{listened: true}
	f.config.HoldListeners = listener
	flows := f.config.Workflows.(*fake.Workflows)
	cache := f.config.Cache.(*fake.Cache)
	var notices, receipts int
	rep := f.config.Reporter.(*reportSpy)
	rep.HeldFunc = func(context.Context, model.HeldNotice) error { notices++; return nil }
	rep.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.State == "expired" {
			receipts++
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	observe := func() {
		cache.WorkflowObject = flows.Object.DeepCopy()
		e.ProcessForTest(t.Context(), flows.Object.Name)
	}
	flows.BeforePatch = func() { flows.Object.ResourceVersion += "1" }
	observe()
	if flows.Patches != 1 || listener.asks != 1 || notices != 0 || flows.Object.Spec.Suspend != nil && *flows.Object.Spec.Suspend {
		t.Fatal("missed conflict", flows.Patches, listener.asks, notices)
	}
	flows.BeforePatch = nil
	listener.listened = false
	deliverConflictExpiry(t, f, observe, order)
	observe()
	observe()
	w := flows.Object
	t.Logf("expired receipts=%d listener lookups=%d patch attempts=%d end=%q shutdown=%q", receipts, listener.asks, flows.Patches, w.Annotations["oberth.ci/hold-end"], w.Spec.Shutdown)
	if receipts == 0 || notices != 0 {
		t.Fatal("expected expiry receipts without a stale opening", receipts, notices)
	}
	if w.Annotations["oberth.ci/hold-end"] != "hold expired" || w.Spec.Shutdown != wf.ShutdownStrategyStop {
		t.Fatal("lost the attended expiry after a suspension conflict")
	}
}

func deliverConflictExpiry(t *testing.T, f *liveResumeFixture, observe func(), order string) {
	t.Helper()
	flows := f.config.Workflows.(*fake.Workflows)
	endPod := func() {
		pod := f.pods.Object
		pod.Status.Phase = core.PodFailed
		pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 7}}
		pod.Status.ContainerStatuses[0].Ready = false
	}
	endNode := func() {
		w := flows.Object
		n := w.Status.Nodes["held"]
		n.Phase, n.TaskResultSynced = wf.NodeFailed, new(true)
		seedTerminalReceipt(t, &n, f.request.Hold, "expired")
		n.Outputs.ExitCode = new("7")
		w.Status.Nodes[n.ID] = n
		w.ResourceVersion += "1"
	}
	switch order {
	case "pod first":
		endPod()
		observe()
		endNode()
	case "node first":
		endNode()
		observe()
		endPod()
	default:
		endPod()
		endNode()
	}
}
