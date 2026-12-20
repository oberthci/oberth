package argojob_test

import (
	"context"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

func TestHoldPauseKeepsFirstMemberThroughPodFirstConflict(t *testing.T) {
	for _, gap := range []bool{false, true} {
		t.Run(map[bool]string{false: "together", true: "pod first"}[gap], func(t *testing.T) {
			checkFirstPauseConflict(t, gap)
		})
	}
}

func checkFirstPauseConflict(t *testing.T, gap bool) {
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
	pod := f.pods.Object
	pod.Status.Phase = core.PodFailed
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 7}}
	pod.Status.ContainerStatuses[0].Ready = false
	if gap {
		observe()
		t.Logf("intermediate Pod=%s, node=%s, patch attempts=%d", pod.Status.Phase, flows.Object.Status.Nodes["held"].Phase, flows.Patches)
	}
	w := flows.Object
	n := w.Status.Nodes["held"]
	n.Phase, n.TaskResultSynced = wf.NodeFailed, new(true)
	seedTerminalReceipt(t, &n, f.request.Hold, "expired")
	n.Outputs.ExitCode = new("7")
	w.Status.Nodes[n.ID] = n
	w.ResourceVersion += "1"
	observe()
	observe()
	w = flows.Object
	t.Logf("expired receipts=%d listener lookups=%d patch attempts=%d end=%q shutdown=%q", receipts, listener.asks, flows.Patches, w.Annotations["oberth.ci/hold-end"], w.Spec.Shutdown)
	if receipts == 0 {
		t.Fatal("fixture did not deliver the expiry")
	}
	if w.Annotations["oberth.ci/hold-end"] != "hold expired" || w.Spec.Shutdown != wf.ShutdownStrategyStop {
		t.Fatal("lost the attended expiry after a suspension conflict")
	}
}
