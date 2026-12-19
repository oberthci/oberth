package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/sourcecontract"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// listenerSpy is the server's answer to "does an agent wait for this run".
type listenerSpy struct {
	listened bool
	asks     int
}

func (l *listenerSpy) HoldListened(context.Context, string) (bool, error) {
	l.asks++
	return l.listened, nil
}

type pauseFixture struct {
	e        *Executor
	native   *pipelineWorkflow
	t        *tracking
	listener *listenerSpy
	plan     admissioncontract.Plan
	runs     *statefake.Runs
	pods     []*core.Pod
}

// newPauseFixture is an assisted run: "held" failed and is held, "sibling"
// still runs, "later" waits for "sibling" and has not started.
func newPauseFixture(t *testing.T, listened bool) *pauseFixture {
	t.Helper()
	commit := strings.Repeat("c", 40)
	b := nativebinding.RunBinding{RunID: "paused-run", RepositoryID: 7, Ref: "refs/heads/fix/demo", Trigger: "branch", Revision: sourcecontract.Revision{Repository: "forge/org/repo", Commit: commit}, Identity: strings.Repeat("d", 64), SpecSHA256: strings.Repeat("e", 64), Workflow: nativebinding.Object{Namespace: "runs", Name: "paused", UID: "native"}}
	leaf := wf.Template{Name: "leaf"}
	addHoldResultOutput(&leaf)
	w := &wf.Workflow{ObjectMeta: meta.ObjectMeta{Name: "paused", Namespace: "runs", UID: "native", ResourceVersion: "1",
		Labels:      map[string]string{nativebinding.EngineLabel: nativebinding.EngineValue, nativebinding.RunLabel: b.RunID, nativebinding.RepositoryLabel: strconv.FormatInt(b.RepositoryID, 10), nativebinding.CommitLabel: commit, nativebinding.TriggerLabel: b.Trigger},
		Annotations: map[string]string{nativebinding.RunIDAnnotation: b.RunID, nativebinding.RefAnnotation: b.Ref, nativebinding.IdentityAnnotation: b.SpecSHA256}},
		Spec: wf.WorkflowSpec{Entrypoint: "pipeline", Templates: []wf.Template{{Name: "pipeline", DAG: &wf.DAGTemplate{Tasks: []wf.DAGTask{{Name: "held", Template: "leaf"}, {Name: "sibling", Template: "leaf"}, {Name: "later", Template: "leaf", Dependencies: []string{"sibling"}}}}}, leaf}},
		Status: wf.WorkflowStatus{Phase: wf.WorkflowRunning, StartedAt: meta.NewTime(time.Unix(100, 0)), Nodes: wf.Nodes{
			"paused":  {ID: "paused", Name: "paused", TemplateName: "pipeline", Type: wf.NodeTypeDAG, Phase: wf.NodeRunning, Children: []string{"held", "sibling"}, StartedAt: meta.NewTime(time.Unix(100, 0))},
			"held":    {ID: "held", Name: "paused.held", DisplayName: "held", TemplateName: "leaf", BoundaryID: "paused", Type: wf.NodeTypePod, Phase: wf.NodeRunning, StartedAt: meta.NewTime(time.Unix(101, 0))},
			"sibling": {ID: "sibling", Name: "paused.sibling", DisplayName: "sibling", TemplateName: "leaf", BoundaryID: "paused", Type: wf.NodeTypePod, Phase: wf.NodeRunning, StartedAt: meta.NewTime(time.Unix(102, 0))},
		}}}
	prepareCollection(w)
	plan := admissioncontract.Plan{Exact: true}
	for _, name := range []string{"held", "sibling", "later"} {
		plan.Entries = append(plan.Entries, admissioncontract.PlanEntry{Path: name, Name: name, Template: "leaf", HoldArmed: true, HoldEligible: true})
	}
	runs := statefake.NewRuns(func() time.Time { return time.Unix(200, 0) })
	r := stateport.Run{Revision: 1, Origin: model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}, WorkflowName: w.Name, WorkflowUID: "native"}}
	r.ID, r.Status, r.HasAdmission = b.RunID, stepmodel.RunRunning, true
	r.Admission.Workflow, r.Admission.Plan = w.DeepCopy(), plan
	runs.SeedRun(r)
	f := &pauseFixture{native: &pipelineWorkflow{w: w}, listener: &listenerSpy{listened: listened}, plan: plan, runs: runs}
	f.e = newTestExecutor(t, Config{Now: func() time.Time { return time.Unix(200, 0) }, Runs: runs, Workflows: f.native, HoldListeners: f.listener, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	f.t = &tracking{binding: b, plan: plan}
	return f
}

func heldHold(generation int64) model.LiveHold {
	return model.LiveHold{HeldNotice: model.HeldNotice{RunID: "paused-run", Step: "held", NodeID: "held", PodUID: "pod-held", Generation: generation, Actionable: true}, PodName: "paused-held", State: "held"}
}

// pass is one observer pass over the live Workflow with these live holds.
func (f *pauseFixture) pass(t *testing.T, holds ...model.LiveHold) {
	t.Helper()
	if err := f.e.steerHoldPause(t.Context(), f.t, f.native.w.DeepCopy(), heldPass{holds, f.pods}); err != nil {
		t.Fatal(err)
	}
	f.native.w.ResourceVersion += "1"
}

func (f *pauseFixture) node(id string, phase wf.NodePhase, result *holdTerminalResult) {
	n := f.native.w.Status.Nodes[id]
	n.Phase = phase
	if result != nil {
		body, _ := json.Marshal(result)
		n.Outputs = &wf.Outputs{ExitCode: new("7"), Parameters: []wf.Parameter{{Name: "oberth-hold-result", Value: wf.AnyStringPtr(string(body))}}}
	}
	f.native.w.Status.Nodes[id] = n
}

func suspended(w *wf.Workflow) bool {
	return w.Spec.Suspend != nil && *w.Spec.Suspend
}

func (f *pauseFixture) requirePaused(t *testing.T, nodes string) {
	t.Helper()
	w := f.native.w
	if !suspended(w) || w.Annotations[holdPauseAnnotation] != nodes || w.Spec.Shutdown != "" {
		t.Fatal("run is not paused for", nodes, w.Spec.Suspend, w.Annotations, w.Spec.Shutdown)
	}
}

func (f *pauseFixture) requireEnded(t *testing.T, reason string) {
	t.Helper()
	w := f.native.w
	if w.Spec.Shutdown != wf.ShutdownStrategyStop || suspended(w) || w.Annotations[holdPauseAnnotation] != "" || w.Annotations[holdEndAnnotation] != reason {
		t.Fatal("run did not end through the stop path", reason, w.Spec.Shutdown, w.Spec.Suspend, w.Annotations)
	}
}

func TestHeldRunPausesAndAPassingResumeContinuesIt(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
	// The resume is accepted and the step reruns in its Pod: still one pause.
	rerunning := heldHold(1)
	rerunning.State = "rerunning"
	f.pass(t, rerunning)
	f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
	// The resumed step passed; the sibling is still running. The run goes on.
	f.node("held", wf.NodeSucceeded, nil)
	f.pass(t)
	w := f.native.w
	if suspended(w) || w.Annotations[holdPauseAnnotation] != "" || w.Annotations[holdEndAnnotation] != "" || w.Spec.Shutdown != "" {
		t.Fatal("a passing resume did not let the run go on", w.Spec.Suspend, w.Annotations, w.Spec.Shutdown)
	}
	if f.listener.asks != 1 {
		t.Fatal("listener asked more than once per held Pod", f.listener.asks)
	}
}

func TestReleasedHoldEndsTheRunOnceRunningStepsFinish(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: "hold released"})
	f.pass(t)
	// Running steps finish: the sibling still runs, so nothing ends yet.
	f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
	f.node("sibling", wf.NodeSucceeded, nil)
	f.pass(t)
	f.requireEnded(t, reasonHoldReleased)
	// A later pass of the stopped Workflow writes nothing more.
	before := f.native.w.DeepCopy()
	f.pass(t)
	if f.native.w.Annotations[holdEndAnnotation] != before.Annotations[holdEndAnnotation] || f.native.w.Spec.Shutdown != before.Spec.Shutdown {
		t.Fatal("stopped run was changed again")
	}
	requireHeldRunVerdict(t, f, reasonHoldReleased)
}

// A sibling whose Pod started but still pulls its image finishes too; a
// Pending node without a Pod, which the pause holds back, does not keep it.
func TestReleasedHoldWaitsForAStartedPendingSibling(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: "hold released"})
	f.node("sibling", wf.NodePending, nil)
	f.pods = []*core.Pod{{ObjectMeta: meta.ObjectMeta{Name: "paused-sibling", Annotations: map[string]string{"workflows.argoproj.io/node-id": "sibling"}}, Status: core.PodStatus{Phase: core.PodPending}}}
	f.pass(t)
	f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
	f.pods = nil
	f.pass(t)
	f.requireEnded(t, reasonHoldReleased)
}

func TestExpiredHoldEndsTheRun(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	f.node("sibling", wf.NodeSucceeded, nil)
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Outcome: "expired", Reason: "assist window"})
	f.pass(t)
	f.requireEnded(t, reasonHoldExpired)
	requireHeldRunVerdict(t, f, reasonHoldExpired)
}

func TestFailedResumeStaysOnePauseAndEndsTheRunWhenItFailsForGood(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	// The resumed step failed inside the window and is held again.
	f.pass(t, heldHold(2))
	f.requirePaused(t, `[{"node":"held","uid":"pod-held"}]`)
	if f.listener.asks != 1 {
		t.Fatal("a second generation of the same hold became a second pause", f.listener.asks)
	}
	f.node("sibling", wf.NodeSucceeded, nil)
	failed := &model.HoldResult{Generation: 2, OperationID: "cycle-2", Outcome: "failed", ExitCode: 7}
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 2, Result: failed})
	f.pass(t)
	f.requireEnded(t, reasonResumedFailed)
	requireHeldRunVerdict(t, f, reasonResumedFailed)
}

func TestHeldRunWithNobodyListeningKeepsRunning(t *testing.T) {
	f := newPauseFixture(t, false)
	f.pass(t, heldHold(1))
	f.pass(t, heldHold(1))
	w := f.native.w
	if suspended(w) || w.Annotations[holdPauseAnnotation] != "" || f.listener.asks != 1 {
		t.Fatal("a run nobody listens to was paused", w.Spec.Suspend, w.Annotations, f.listener.asks)
	}
	f.node("sibling", wf.NodeSucceeded, nil)
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: "hold released"})
	f.pass(t)
	if f.native.w.Spec.Shutdown != "" || f.native.w.Annotations[holdEndAnnotation] != "" {
		t.Fatal("a run nobody listens to was ended", f.native.w.Spec.Shutdown, f.native.w.Annotations)
	}
}

// A hold the server would refuse to resume by rule (a secret step follows,
// the native deadline is too near) never pauses, and nobody is asked.
func TestHoldTheServerRefusesNeverPauses(t *testing.T) {
	f := newPauseFixture(t, true)
	refused := heldHold(1)
	refused.Actionable, refused.Reason = false, model.HoldSecretStepReason
	f.pass(t, refused)
	if suspended(f.native.w) || f.listener.asks != 0 {
		t.Fatal("a hold the server refuses paused the run", f.native.w.Spec.Suspend, f.listener.asks)
	}
	f.e.config.HoldListeners = nil
	f.pass(t, heldHold(1))
	if suspended(f.native.w) {
		t.Fatal("a run paused although nobody can be asked")
	}
}

func requireHeldRunVerdict(t *testing.T, f *pauseFixture, reason string) {
	t.Helper()
	w := f.native.w.DeepCopy()
	w.Status.Phase = wf.WorkflowFailed
	root := w.Status.Nodes["paused"]
	root.Phase = wf.NodeFailed
	w.Status.Nodes["paused"] = root
	o, err := Project(t.Context(), Projection{Plan: f.plan, Workflow: w})
	if err != nil {
		t.Fatal(err)
	}
	if o.Status != stepmodel.RunFailed || o.Reason != reason {
		t.Fatal("run ended by its hold must fail for the hold's reason", o.Status, o.Reason)
	}
	for _, s := range o.Steps {
		if s.Path == "later" && (s.Status != stepmodel.StepSkipped || s.DisplayReason != reasonNotReached) {
			t.Fatal("a step that never started must show as not run", s)
		}
	}
	// A user's stop of the same Workflow stays a cancellation.
	delete(w.Annotations, holdEndAnnotation)
	if o, err = Project(t.Context(), Projection{Plan: f.plan, Workflow: w}); err != nil || o.Status != stepmodel.RunCancelled {
		t.Fatal("a stop without the hold end became a failure", o.Status, err)
	}
	w.Annotations[holdEndAnnotation] = reason
	requireHeldRunPushResumable(t, f, w)
}

// requireHeldRunPushResumable: the ended run can still be resumed by a push.
func requireHeldRunPushResumable(t *testing.T, f *pauseFixture, w *wf.Workflow) {
	t.Helper()
	if err := resumableWorkflow(w); err != nil {
		t.Fatal("a run ended by its hold refused a push resume", err)
	}
	sealed, err := f.e.config.Runs.Run(t.Context(), "paused-run")
	if err != nil {
		t.Fatal(err)
	}
	if err = sameLiveSpec(sealed.Admission.Workflow, w); err != nil {
		t.Fatal("the stop that ended a held run reads as a changed spec", err)
	}
}

// The other way round: a step-only resume of one paused hold fences its own
// Pods; when its retry is released the other paused hold keeps the suspend.
func TestUpstreamRetryLeavesTheOtherHoldPaused(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	w := f.native.w
	w.Annotations[holdPauseAnnotation] = `[{"node":"held","uid":"pod-held"},{"node":"sibling","uid":"pod-sibling"}]`
	if !pausedOnlyByHold(w) {
		t.Fatal("a step-only resume would be refused under the hold pause")
	}
	pending := upstreamRetry{FromStep: "held", Operation: "cycle-1", Hold: model.HeldNotice{NodeID: "held", PodUID: "pod-held", Generation: 1}}
	changes, err := upstreamRetryChanges(t.Context(), w, w.DeepCopy(), pending)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.e.patchUpstream(t.Context(), w.DeepCopy(), changes); err != nil {
		t.Fatal(err)
	}
	w = f.native.w
	if !suspended(w) || w.Annotations[holdPauseAnnotation] != `[{"node":"sibling","uid":"pod-sibling"}]` || w.Annotations[upstreamRetryAnnotation] == "" {
		t.Fatal("the retried hold stayed paused or the other left the pause", w.Annotations)
	}
	if err = f.e.releaseUpstreamRetry(t.Context(), f.t.binding, w.DeepCopy(), pending); err != nil {
		t.Fatal(err)
	}
	w = f.native.w
	if !suspended(w) || w.Annotations[holdPauseAnnotation] != `[{"node":"sibling","uid":"pod-sibling"}]` || w.Annotations[upstreamRetryAnnotation] != "" {
		t.Fatal("releasing the upstream retry released the hold pause's suspend", w.Spec.Suspend, w.Annotations)
	}
	// A lost acknowledgement of that release is still a success.
	if err = f.e.upstreamRetryReply(t.Context(), w, errors.New("reply lost")); err != nil {
		t.Fatal("released upstream retry under a hold pause read as pending", err)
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

// A user's stop saved before the hold ends wins: the observer writes no hold
// end, so the user's own stop ends the run as cancelled.
func TestSavedUserStopKeepsTheRunCancelled(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	_, err := f.runs.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: "paused-run", Revision: 1})
	if err != nil {
		t.Fatal(err)
	}
	f.node("sibling", wf.NodeSucceeded, nil)
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: "hold released"})
	f.pass(t)
	w := f.native.w
	if w.Spec.Shutdown != "" || w.Annotations[holdEndAnnotation] != "" {
		t.Fatal("the hold end overrode a saved user stop", w.Spec.Shutdown, w.Annotations)
	}
}

// An offloaded graph is read while a hold pause waits, even after every held
// Pod ended; else the pause could never lift or end.
func TestPausedOffloadedRunReadsItsGraph(t *testing.T) {
	w := &wf.Workflow{Status: wf.WorkflowStatus{OffloadNodeStatusVersion: "v1"}}
	if holdGraphNeeded(&tracking{}, w, nil) {
		t.Fatal("an unpaused run without held Pods read its offloaded graph")
	}
	w.Annotations = map[string]string{holdPauseAnnotation: `[{"node":"held","uid":"pod-held"}]`}
	if !holdGraphNeeded(&tracking{}, w, nil) {
		t.Fatal("a paused offloaded run never reads its graph")
	}
}

// A held step whose failure the pipeline tolerates (continueOn) pauses the run
// like any other, but its release does not end the run: it goes on as today.
func TestToleratedHeldFailureDoesNotEndTheRun(t *testing.T) {
	f := newPauseFixture(t, true)
	f.native.w.Spec.Templates[0].DAG.Tasks[0].ContinueOn = &wf.ContinueOn{Failed: true}
	f.pass(t, heldHold(1))
	f.node("sibling", wf.NodeSucceeded, nil)
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Reason: "hold released"})
	f.pass(t)
	w := f.native.w
	if suspended(w) || w.Spec.Shutdown != "" || w.Annotations[holdEndAnnotation] != "" || w.Annotations[holdPauseAnnotation] != "" {
		t.Fatal("a tolerated failure ended the run", w.Spec.Suspend, w.Spec.Shutdown, w.Annotations)
	}
}

// A hold that ends without a fix while another hold's step-only retry is still
// pending ends that retry too: a resumed successor must not start suspended.
// A forced cancel during the exit handlers keeps the run's verdict.
func TestHoldEndClearsAPendingUpstreamRetry(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	f.native.w.Annotations[upstreamRetryAnnotation] = `{"FromStep":"setup"}`
	f.node("sibling", wf.NodeSucceeded, nil)
	f.node("held", wf.NodeFailed, &holdTerminalResult{PodUID: "pod-held", Generation: 1, Outcome: "expired", Reason: "assist window"})
	f.pass(t)
	w := f.native.w
	if suspended(w) || w.Annotations[upstreamRetryAnnotation] != "" || w.Annotations[holdPauseAnnotation] != "" || heldRunEnd(w) != reasonHoldExpired {
		t.Fatal("a pending upstream retry kept the ended run suspended", w.Spec.Suspend, w.Annotations, w.Spec.Shutdown)
	}
	// The pending retry's lost acknowledgement must not read as released.
	if f.e.upstreamRetryReply(t.Context(), w, errors.New("reply lost")) == nil {
		t.Fatal("a retry the hold end stopped was reported released")
	}
	w = w.DeepCopy()
	w.Spec.Shutdown = wf.ShutdownStrategyTerminate
	if status, reason := runVerdict(w, nil, true); status != stepmodel.RunFailed || reason != reasonHoldExpired {
		t.Fatal("a later cancel changed the verdict of a run its hold ended", status, reason)
	}
}

// The hold pause and an upstream retry both own spec.suspend; each removes
// only its own annotation and suspend stays while the other remains.
func TestHoldPauseAndUpstreamRetryShareTheSuspend(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	f.native.w.Annotations[upstreamRetryAnnotation] = `{"FromStep":"setup"}`
	if pausedOnlyByHold(f.native.w) {
		t.Fatal("an upstream retry's suspend read as the hold pause's alone")
	}
	f.node("held", wf.NodeSucceeded, nil)
	f.pass(t)
	w := f.native.w
	if !suspended(w) || w.Annotations[holdPauseAnnotation] != "" || w.Annotations[upstreamRetryAnnotation] == "" {
		t.Fatal("lifting the hold pause released the upstream retry's suspend", w.Spec.Suspend, w.Annotations)
	}
	// A step-only resume takes its node out of the pause; other nodes stay.
	pause := map[string]string{holdPauseAnnotation: `[{"node":"held","uid":"pod-held"},{"node":"sibling","uid":"pod-sibling"}]`}
	dropPausedHold(pause, "held")
	if pause[holdPauseAnnotation] != `[{"node":"sibling","uid":"pod-sibling"}]` {
		t.Fatal(pause)
	}
	dropPausedHold(pause, "sibling")
	if _, ok := pause[holdPauseAnnotation]; ok {
		t.Fatal("an empty pause stayed", pause)
	}
}

// While paused, the held step can still be resumed in place and from a step.
func TestHoldPauseKeepsEveryResume(t *testing.T) {
	f := newPauseFixture(t, true)
	f.pass(t, heldHold(1))
	sealed, err := f.e.config.Runs.Run(t.Context(), "paused-run")
	if err != nil {
		t.Fatal(err)
	}
	if err = sameLiveSpec(sealed.Admission.Workflow, f.native.w); err != nil {
		t.Fatal("the hold pause reads as a changed spec", err)
	}
	if !pausedOnlyByHold(f.native.w) {
		t.Fatal("a step-only resume is refused under the hold pause")
	}
	foreign := f.native.w.DeepCopy()
	delete(foreign.Annotations, holdPauseAnnotation)
	if sameLiveSpec(sealed.Admission.Workflow, foreign) == nil {
		t.Fatal("a suspend nobody owns passed as the sealed spec")
	}
}
