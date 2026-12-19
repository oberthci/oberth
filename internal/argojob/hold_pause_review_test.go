package argojob

import (
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldStopSkipsUnstartedLockWaiter(t *testing.T) {
	f := newPauseFixture(t, true)
	f.node("sibling", wf.NodePending, nil)
	n := f.native.w.Status.Nodes["sibling"]
	n.SynchronizationStatus = &wf.NodeSynchronizationStatus{Waiting: "ci/Mutex/demo/check"}
	f.native.w.Status.Nodes["sibling"] = n
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: "hold released"})
	f.pass(t)
	f.requireEnded(t, reasonHoldReleased)
	w := f.native.w
	// Argo v4.0.16 operator.go:1437-44 fails a pending synchronization waiter without ever creating a Pod.
	n.Phase, n.Message = wf.NodeFailed, "Stopped with strategy 'Stop'"
	w.Status.Nodes[n.ID] = n
	w.Status.Phase = wf.WorkflowFailed
	o, err := Project(t.Context(), Projection{Plan: f.plan, Workflow: w})
	if err != nil {
		t.Fatal(err)
	}
	found := 0
	for _, s := range o.Steps {
		if s.Path == "sibling" || s.Path == "later" {
			found++

			if s.Status != stepmodel.StepSkipped || s.DisplayReason != reasonNotReached {
				t.Error("never started but counted as a failure", s.Path, s.Status, s.DisplayReason)
			}
		}
	}
	if found != 2 {
		t.Fatal("missing rows")
	}
}

func TestHoldPauseAllowsFromStepPlanning(t *testing.T) {
	w, plan, h := upstreamGraph()
	w.Spec.Suspend = new(true)
	w.Annotations = map[string]string{holdPauseAnnotation: `[{"node":"test","uid":"pod-test"}]`}
	_, _, err := planFromStep(t.Context(), w, fromStepInput{plan, h, "gen", nil})
	if err != nil {
		t.Fatal(err)
	}

	delete(w.Annotations, holdPauseAnnotation)
	if _, _, err = planFromStep(t.Context(), w, fromStepInput{plan, h, "gen", nil}); err == nil {
		t.Fatal("foreign suspend allowed an upstream retry")
	}
}

func TestHoldPauseBindsReceiptToPod(t *testing.T) {
	for _, tc := range []struct {
		uid      string
		restarts int32
		want     string
	}{
		{"pod-held", 0, reasonHoldReleased},
		{"old-pod", 0, reasonHoldUnfixed},
		{"", 0, reasonHoldUnfixed},
		{"pod-held", 1, reasonHoldUnfixed},
	} {
		f := newPauseFixture(t, true)
		f.pass(t, heldHold(1))
		f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: tc.uid, Generation: 1, Reason: "hold released"})
		f.node("sibling", wf.NodeSucceeded, nil)
		w := f.native.w
		n := w.Status.Nodes["held"]
		n.FailedPodRestarts = tc.restarts
		w.Status.Nodes[n.ID] = n
		f.pass(t)
		f.requireEnded(t, tc.want)
	}
}

func TestHoldPauseWaitsForEveryMember(t *testing.T) {
	for _, first := range []string{"held", "sibling"} {
		for _, release := range []bool{false, true} {
			f := newPauseFixture(t, true)
			other := heldHold(1)
			other.Step, other.NodeID, other.PodUID, other.PodName = "sibling", "sibling", "pod-sibling", "paused-sibling"
			f.pass(t, heldHold(1), other)
			f.listener.listened = false
			last := other
			if first == "sibling" {
				last = heldHold(1)
			}
			f.node(first, wf.NodeSucceeded, nil)
			f.pass(t, last)
			if !suspended(f.native.w) {
				t.Fatal("first pass lifted another hold", first)
			}
			if release {
				f.node(last.NodeID, wf.NodeFailed, &holdTerminalResult{PodUID: last.PodUID, Generation: 1, Reason: "hold released"})
				f.pass(t)
				f.requireEnded(t, reasonHoldReleased)
			} else {
				f.node(last.NodeID, wf.NodeSucceeded, nil)
				f.pass(t)
				if suspended(f.native.w) || f.native.w.Spec.Shutdown != "" {
					t.Fatal("all holds passed but run did not continue")
				}
			}
		}
	}
}

func TestHoldCleanupKeepsFailureDependenciesOnly(t *testing.T) {
	f := newPauseFixture(t, true)
	w := f.native.w
	w.Spec.OnExit = "leaf"
	dag := w.Spec.Templates[0].DAG
	dag.Tasks = append(dag.Tasks,
		wf.DAGTask{Name: "cleanup", Template: "leaf", Depends: "held.Failed || held.Errored"},
		wf.DAGTask{Name: "logs", Template: "leaf", Dependencies: []string{"cleanup"}},
		wf.DAGTask{Name: "unrelated", Template: "leaf", Depends: "held.Failed && later.Succeeded"})
	sealed := w.DeepCopy()
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: "hold released"})
	f.node("sibling", wf.NodeSucceeded, nil)
	f.pass(t)
	w = f.native.w
	if suspended(w) || !w.Spec.Shutdown.ShouldExecute(false) || w.Spec.OnExit != "leaf" || w.Spec.Templates[0].DAG.Target != "held cleanup logs" {
		t.Fatal("cleanup blocked or unrelated work allowed", w.Spec.Shutdown, w.Spec.Templates[0].DAG)
	}
	if err := sameLiveSpec(sealed, w); err != nil {
		t.Fatal(err)
	}
	w.Status.Phase = wf.WorkflowFailed
	if status, reason := runVerdict(w, nil, false); status != stepmodel.RunFailed || reason != reasonHoldReleased {
		t.Fatal("cleanup lost the failure", status, reason)
	}
	if restored := withoutHoldPause(sealed, w); restored.Spec.Templates[0].DAG.Target != "" {
		t.Fatal("resume would inherit restricted targets")
	}
	w.Spec.Templates[0].DAG.Target += " later"
	if sameLiveSpec(sealed, w) == nil {
		t.Fatal("foreign target change accepted")
	}
}
