package argojob

import (
	"encoding/json"
	"slices"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/util/logging"
	"github.com/argoproj/argo-workflows/v4/workflow/templateresolution"
	"github.com/argoproj/argo-workflows/v4/workflow/validate"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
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
	requireSkippedHoldBranch(t, o.Steps)
}

func requireSkippedHoldBranch(t *testing.T, steps []stepmodel.RunStep) {
	t.Helper()
	for _, path := range []string{"sibling", "later"} {
		i := slices.IndexFunc(steps, func(s stepmodel.RunStep) bool { return s.Path == path })
		if i == -1 || steps[i].Status != stepmodel.StepSkipped || steps[i].DisplayReason != reasonNotReached {
			t.Fatal("expected skipped step", path, steps)
		}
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
				f.requireFailure(t, reasonHoldReleased)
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

// Only the matching release can lift the pause. A failed dispatch, a
// different release or an expired hold cannot spend an earlier go-on choice.
func TestGoOnReleaseLetsThePausedRunGoOn(t *testing.T) {
	for _, tc := range []struct {
		release    bool
		generation int64
		want       string
	}{
		{true, 1, ""},
		{false, 1, reasonHoldReleased},
		{true, 2, reasonHoldReleased},
	} {
		f := newPauseFixture(t, true)
		f.pass(t, heldHold(1))
		if err := f.e.markGoOn(t.Context(), f.native.w.DeepCopy(), heldHold(1)); err != nil {
			t.Fatal(err)
		}
		f.pass(t, heldHold(1))
		f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
		f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: tc.generation, Reason: reasonHoldReleased, GoOn: tc.release})
		f.node("sibling", wf.NodeSucceeded, nil)
		f.pass(t)
		w := f.native.w
		if tc.want != "" {
			f.requireEnded(t, tc.want)
		} else if suspended(w) || w.Spec.Shutdown != "" || w.Annotations[holdEndAnnotation] != "" {
			t.Fatal("matching go-on release did not continue", w.Annotations)
		}
	}
}

func TestGoOnKeepsTheOtherHoldPaused(t *testing.T) {
	f := newPauseFixture(t, true)
	sibling := heldHold(1)
	sibling.Step, sibling.NodeID, sibling.PodUID, sibling.PodName = "sibling", "sibling", "pod-sibling", "paused-sibling"
	f.pass(t, heldHold(1), sibling)
	if err := f.e.markGoOn(t.Context(), f.native.w.DeepCopy(), heldHold(1)); err != nil {
		t.Fatal(err)
	}
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: reasonHoldReleased, GoOn: true})
	f.pass(t, sibling)
	if !suspended(f.native.w) {
		t.Fatal("another hold still needs the pause")
	}
	f.node("sibling", wf.NodeSucceeded, nil)
	f.pass(t)
	if suspended(f.native.w) || f.native.w.Spec.Shutdown != "" {
		t.Fatal("other hold passed but run did not continue")
	}
}

func TestGoOnNeedsBothTheServerChoiceAndHelperRelease(t *testing.T) {
	for _, op := range []string{"abandon", goOnOperation} {
		o, _ := noticeOwner(t, 1800, 300)
		_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, Op: "release", OperationID: op})
		o.mu.Lock()
		r := o.terminalResultLocked()
		o.mu.Unlock()
		if frame.Type != "closed" || r.GoOn != (op == goOnOperation) || r.Reason != reasonHoldReleased {
			t.Fatal("wrong helper receipt", frame, r)
		}
		f := newPauseFixture(t, true)
		f.pass(t, heldHold(1))
		r.PodUID = "pod-held"
		f.node("held", wf.NodeFailed, &r)
		f.node("sibling", wf.NodeSucceeded, nil)
		f.pass(t)
		f.requireEnded(t, reasonHoldReleased)
	}
}

func TestHoldCleanupHonorsAndRestoresAuthoredTargets(t *testing.T) {
	f := newPauseFixture(t, true)
	w := f.native.w
	dag := w.Spec.Templates[0].DAG
	dag.Tasks = append(dag.Tasks,
		wf.DAGTask{Name: "excluded", Template: "leaf", Depends: "held.Failed"},
		wf.DAGTask{Name: "cleanup", Template: "leaf", Depends: "held.Failed && sibling.Succeeded"})
	dag.Target = "later cleanup"
	sealed := w.DeepCopy()
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: reasonHoldReleased})
	f.node("sibling", wf.NodeSucceeded, nil)
	f.pass(t)
	w = f.native.w
	if target := w.Spec.Templates[0].DAG.Target; target != "held cleanup" {
		t.Fatal("cleanup changed the authored task set", target)
	}
	if err := sameLiveSpec(sealed, w); err != nil {
		t.Fatal(err)
	}
	changes := resumeHoldChanges(w, withoutHoldPause(sealed, w))
	if len(changes) != 1 || changes[0]["path"] != "/spec/templates/0/dag/target" || changes[0]["value"] != "later cleanup" {
		t.Fatal("successor lost original targets", changes)
	}
}

func TestHoldStopRetainsCollectedAttemptEvidence(t *testing.T) {
	f := newPauseFixture(t, true)
	w := f.native.w
	w.Spec.Shutdown = wf.ShutdownStrategyStop
	w.Annotations[holdEndAnnotation] = reasonHoldReleased
	n := w.Status.Nodes["sibling"]
	n.Phase, n.Message = wf.NodeFailed, "Stopped with strategy 'Stop'"
	n.SynchronizationStatus = &wf.NodeSynchronizationStatus{Waiting: "ci/Mutex/demo/check"}
	for _, prev := range []stateport.Node{{PodUID: "collected"}, {Status: stepmodel.StepRunning}, {Exit: new(1)}, {PodReplaced: true}} {
		prev.NodeID = n.ID
		if stoppedLockWait(projectionInput{w: w, previousNodes: []stateport.Node{prev}}, n) {
			t.Fatal("lost prior execution evidence", prev)
		}
	}
}

func TestHoldCleanupNestedFailureKeepsBothDAGBoundaries(t *testing.T) {
	f := newPauseFixture(t, true)
	w := f.native.w
	outer := w.Spec.Templates[0].DAG
	outer.Tasks[0] = wf.DAGTask{Name: "stage", Template: "stage"}
	outer.Tasks = append(outer.Tasks, wf.DAGTask{Name: "release", Template: "leaf", Depends: "stage.Failed"})
	w.Spec.Templates = append(w.Spec.Templates, wf.Template{Name: "stage", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{
		{Name: "held", Template: "leaf"}, {Name: "collect", Template: "leaf", Depends: "held.Failed"}, {Name: "other", Template: "leaf"},
	}}})
	root := w.Status.Nodes[w.Name]
	root.Children = []string{"stage", "sibling"}
	w.Status.Nodes[root.ID] = root
	w.Status.Nodes["stage"] = wf.NodeStatus{ID: "stage", Type: wf.NodeTypeDAG, Name: w.Name + ".stage", TemplateName: "stage", BoundaryID: w.Name, Children: []string{"held"}, Phase: wf.NodeRunning}
	n := w.Status.Nodes["held"]
	n.Name, n.BoundaryID = w.Name+".stage.held", "stage"
	w.Status.Nodes[n.ID] = n
	sealed := w.DeepCopy()
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: reasonHoldReleased})
	f.node("sibling", wf.NodeSucceeded, nil)
	f.pass(t)
	w = f.native.w
	if w.Spec.Shutdown != "" || w.Spec.Templates[0].DAG.Target != "stage release" || w.Spec.Templates[2].DAG.Target != "held collect" {
		t.Fatal("lost cleanup or widened an unrelated branch", w.Spec.Shutdown, w.Spec.Templates[0].DAG.Target, w.Spec.Templates[2].DAG.Target)
	}
	f.node("stage", wf.NodeFailed, nil)
	if err := sameLiveSpec(sealed, w); err != nil {
		t.Fatal(err)
	}
	if changes := resumeHoldChanges(w, withoutHoldPause(sealed, w)); len(changes) != 2 {
		t.Fatal("resume lost a DAG", changes)
	}
}

func cleanupWithWaiter(t *testing.T) *pauseFixture {
	t.Helper()
	f := newPauseFixture(t, true)
	w := f.native.w
	dag := w.Spec.Templates[0].DAG
	dag.Tasks[2].Dependencies, dag.Tasks[2].Depends = nil, "sibling.Succeeded"
	dag.Tasks = append(dag.Tasks,
		wf.DAGTask{Name: "cleanup", Template: "leaf", Depends: "held.Failed"},
		wf.DAGTask{Name: "lock-dependent", Template: "leaf", Depends: "held.Failed && sibling.Succeeded"})
	w.Spec.OnExit = "leaf"
	w.Spec.Templates[1].Container = &core.Container{Image: "example.test/build:1", Command: []string{"true"}}
	locked := w.Spec.Templates[1].DeepCopy()
	locked.Name = "locked"
	locked.Synchronization = &wf.Synchronization{Mutexes: []*wf.Mutex{{Name: "check"}}}
	w.Spec.Templates = append(w.Spec.Templates, *locked)
	dag.Tasks[1].Template = locked.Name
	f.node("sibling", wf.NodePending, nil)
	n := w.Status.Nodes["sibling"]
	n.TemplateName = locked.Name
	n.SynchronizationStatus = &wf.NodeSynchronizationStatus{Waiting: "runs/Mutex/check"}
	w.Status.Nodes[n.ID] = n
	return f
}

func holdCleanupCase(t *testing.T) (*pauseFixture, *wf.Workflow) {
	t.Helper()
	f := cleanupWithWaiter(t)
	sealed := f.native.w.DeepCopy()
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: reasonHoldReleased})
	f.pass(t)
	return f, sealed
}

func TestHoldCleanupAllowsFailurePathWithUnstartedLockWaiter(t *testing.T) {
	f, sealed := holdCleanupCase(t)
	w := f.native.w
	if suspended(w) || w.Spec.Shutdown.Enabled() || w.Spec.OnExit != "leaf" || w.Spec.Templates[0].DAG.Target != "held cleanup" ||
		w.Status.Nodes["sibling"].Phase != wf.NodeOmitted {
		t.Fatal("lock waiter prevented authored cleanup", w.Spec.Shutdown, w.Spec.Templates[0].DAG.Target, w.Status.Nodes["sibling"])
	}
	if err := sameLiveSpec(sealed, w); err != nil {
		t.Fatal(err)
	}
	w.Status.Phase = wf.WorkflowFailed
	o, err := Project(t.Context(), Projection{Plan: f.plan, Workflow: w})
	if err != nil {
		t.Fatal(err)
	}
	requireSkippedHoldBranch(t, o.Steps)
}

func HoldCleanupControllerInputForTest(t *testing.T, late bool) []byte {
	t.Helper()
	f := cleanupWithWaiter(t)
	w := f.native.w
	dag := w.Spec.Templates[0].DAG
	dag.FailFast = new(false)
	dag.Tasks = append(dag.Tasks, wf.DAGTask{Name: "other", Template: "leaf"})
	root := w.Status.Nodes[w.Name]
	root.Children = append(root.Children, "other")
	w.Status.Nodes[w.Name] = root
	n := w.Status.Nodes["held"]
	n.ID, n.Name, n.DisplayName = "other", w.Name+".other", "other"
	w.Status.Nodes[n.ID] = n
	requireCleanupSpecValid(t, w)
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: reasonHoldReleased})
	n.Phase, n.TaskResultSynced = wf.NodeFailed, new(!late)
	n.Outputs = &wf.Outputs{ExitCode: new("7")}
	f.native.w.Status.Nodes[n.ID] = n
	f.pass(t)
	if late {
		if !suspended(f.native.w) || f.native.w.Spec.Shutdown.Enabled() {
			t.Error("pause ended before the sibling's task result synced")
		}
		n.TaskResultSynced = new(true)
		f.native.w.Status.Nodes[n.ID] = n
		f.pass(t)
	}
	requireCleanupSpecValid(t, f.native.w)
	raw, err := json.Marshal(f.native.w)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func requireCleanupSpecValid(t *testing.T, w *wf.Workflow) {
	t.Helper()
	submission := w.DeepCopy()
	submission.Status = wf.WorkflowStatus{}
	ctx := logging.TestContext(t.Context())
	if err := validate.ValidateWorkflow(ctx, &templateresolution.NullWorkflowTemplateNamespacedGetter{},
		&templateresolution.NullClusterWorkflowTemplateGetter{}, submission, nil, validate.ValidateOpts{Submit: true}); err != nil {
		t.Fatal("invalid cleanup workflow", err)
	}
}
