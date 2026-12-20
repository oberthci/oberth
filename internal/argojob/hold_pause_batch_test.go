package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

func TestHoldPauseOwnsBatchBeforeOpening(t *testing.T) {
	f := liveResume(t)
	b := nativeHeldSiblings(t, f)
	f.pods.ExecFunc = actionableTransport(f, 1)
	listener := &pauseListener{listened: true}
	f.config.HoldListeners = listener
	flows := f.config.Workflows.(*fake.Workflows)
	cache := f.config.Cache.(*fake.Cache)
	other := f.config.Pods.(heldSiblings).second
	orig := other.Status.ContainerStatuses
	other.Status.ContainerStatuses = nil
	other.Status.Phase = core.PodPending
	cache.PodObjects = []*core.Pod{f.pods.Object, other}
	w := flows.Object
	for _, id := range []string{"held", "other"} {
		n := w.Status.Nodes[id]
		n.Phase = wf.NodePending
		w.Status.Nodes[id] = n
	}
	var offered []string
	var first model.LiveHold
	rep := f.config.Reporter.(*reportSpy)
	rep.HeldFunc = func(_ context.Context, h model.HeldNotice) error {
		if h.Actionable {
			offered = append(offered, h.NodeID)
		}
		return nil
	}
	rep.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.NodeID == "held" {
			first = h
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	observe := func() {
		cache.WorkflowObject = flows.Object.DeepCopy()
		e.ProcessForTest(t.Context(), flows.Object.Name)
	}
	observe()
	if !first.ResumePending() || listener.asks != 1 || len(offered) != 0 {
		t.Fatalf("expected one reserved pending hold, got reason=%q lookups=%d notices=%v", first.Reason, listener.asks, offered)
	}
	listener.listened = false
	other.Status.ContainerStatuses = orig
	other.Status.Phase = core.PodRunning
	for _, id := range []string{"held", "other"} {
		n := w.Status.Nodes[id]
		n.Phase = wf.NodeRunning
		w.Status.Nodes[id] = n
	}
	w.ResourceVersion += "1"
	observe()
	w = flows.Object
	requireAttendedBatch(t, w, offered, listener.asks)
	compositionOK(t, e.Abandon(t.Context(), f.request.Binding, b))
	settleAttendedBatch(t, f, w, b)
	w.ResourceVersion += "1"
	observe()
	observe()
	w = flows.Object
	t.Logf("after A passed and B was released: end=%q shutdown=%q suspended=%t", w.Annotations["oberth.ci/hold-end"], w.Spec.Shutdown, w.Spec.Suspend != nil && *w.Spec.Suspend)
	if w.Annotations["oberth.ci/hold-end"] != "hold released" {
		t.Fatal("the default release did not end this attended pause")
	}
}

func settleAttendedBatch(t *testing.T, f *liveResumeFixture, w *wf.Workflow, b model.LiveHold) {
	t.Helper()
	for _, pod := range f.config.Cache.(*fake.Cache).PodObjects {
		h, phase, code := f.request.Hold, wf.NodeSucceeded, int32(0)
		pod.Status.Phase = core.PodSucceeded
		if string(pod.UID) == b.PodUID {
			h, phase, code = b, wf.NodeFailed, 7
			pod.Status.Phase = core.PodFailed
		}
		pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: code}}
		pod.Status.ContainerStatuses[0].Ready = false
		n := w.Status.Nodes[h.NodeID]
		n.Phase, n.TaskResultSynced = phase, new(true)
		if phase == wf.NodeFailed {
			raw, err := json.Marshal(map[string]any{"pod_uid": h.PodUID, "generation": h.Generation, "reason": "hold released", "original_exit": 7, "outcome": ""})
			compositionOK(t, err)
			n.Outputs = &wf.Outputs{Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(raw))}}}
		} else {
			seedTerminalReceipt(t, &n, h, "passed")
		}
		n.Outputs.ExitCode = new(fmt.Sprint(code))
		w.Status.Nodes[h.NodeID] = n
	}
}

func requireAttendedBatch(t *testing.T, w *wf.Workflow, offered []string, asks int) {
	t.Helper()
	if len(offered) != 2 || !ownsNativeHoldPause(w) {
		t.Fatalf("expected both offers and a pause: %v, %v", offered, w.Spec.Suspend)
	}
	var members []struct{ Node, UID string }
	compositionOK(t, json.Unmarshal([]byte(w.Annotations["oberth.ci/hold-pause"]), &members))
	if len(members) != 2 || asks != 1 {
		t.Errorf("journal opened %v with pause members %v and %d listener reads", offered, members, asks)
	}
}
