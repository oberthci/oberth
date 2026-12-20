package argojob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

type pauseListener struct {
	listened bool
	asks     int
}

func (l *pauseListener) HoldListened(context.Context, string) (bool, error) {
	l.asks++
	return l.listened, nil
}

type observerPauseCase struct {
	name, boundary string
	listened, want bool
}

// The native observer's hold pass is what pauses a held run: only for an
// hold that cleared resume policy on a run an agent listens to (#2618).
func TestObserverPausesAHeldRunOnlyWhenAnAgentListens(t *testing.T) {
	for _, c := range []observerPauseCase{
		{"agent listens", "", true, true},
		{"nobody listens", "", false, false},
		{"later secret step", model.HoldSecretStepReason, true, true},
		{"server refuses the resume", model.HoldDeadlineReason, true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f, listener := observerPauseFixture(t, c)
			// The held notice wakes a waiting agent and ends its wait: ask first.
			askedFirst := false
			f.config.Reporter.(*reportSpy).HeldFunc = func(context.Context, model.HeldNotice) error {
				askedFirst = listener.asks > 0
				return nil
			}
			compositionOK(t, newTestExecutor(t, f.config).ObserveHoldsForTest(t.Context(), f.request.Binding))
			blocked := c.boundary == model.HoldDeadlineReason
			if !blocked && !askedFirst {
				t.Fatal("listener asked after the held notice woke it")
			}
			w := f.config.Workflows.(*fake.Workflows).Object
			paused := w.Spec.Suspend != nil && *w.Spec.Suspend && w.Annotations["oberth.ci/hold-pause"] != ""
			if paused != c.want {
				t.Fatal("hold pause", c.name, paused, w.Spec.Suspend, w.Annotations)
			}
			if blocked && listener.asks != 0 {
				t.Fatal("a hold the server refuses asked for a listener", listener.asks)
			}
			if c.want {
				requireOnePause(t, f, listener)
			}
		})
	}
}

func observerPauseFixture(t *testing.T, c observerPauseCase) (*liveResumeFixture, *pauseListener) {
	t.Helper()
	var f *liveResumeFixture
	if c.boundary != "" {
		f = blockedHoldFixture(t, c.boundary)
	} else {
		f = liveResume(t)
		nativeHeldSiblings(t, f)
		f.pods.ExecFunc = actionableTransport(f, 1)
	}
	listener := &pauseListener{listened: c.listened}
	f.config.HoldListeners = listener
	return f, listener
}

// requireOnePause: paused, the hold stays open to a resume in place, and the
// run is not paused twice.
func requireOnePause(t *testing.T, f *liveResumeFixture, listener *pauseListener) {
	t.Helper()
	w := f.config.Workflows.(*fake.Workflows).Object
	var seen []model.LiveHold
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		seen = append(seen, h)
		return nil
	}
	patches := f.config.Workflows.(*fake.Workflows).Patches
	if cache, ok := f.config.Cache.(*fake.Cache); ok && cache.WorkflowObject != nil {
		cache.WorkflowObject = w.DeepCopy() // the informer sees the pause
	}
	compositionOK(t, newTestExecutor(t, f.config).ObserveHoldsForTest(t.Context(), f.request.Binding))
	held := seen[slices.IndexFunc(seen, func(h model.LiveHold) bool { return h.NodeID == f.request.Hold.NodeID })]
	if !held.Actionable || f.config.Workflows.(*fake.Workflows).Patches != patches {
		t.Fatal("the pause closed the hold or paused again", held.Reason, held.Detail, listener.asks)
	}
}

func TestObserverCountsBothHoldsBeforeWakingWaiter(t *testing.T) {
	f, listener := observerPauseFixture(t, observerPauseCase{listened: true})
	f.config.Cache.(*fake.Cache).PodObjects = []*core.Pod{f.pods.Object, f.config.Pods.(heldSiblings).second}
	var notices int
	f.config.Reporter.(*reportSpy).HeldFunc = func(_ context.Context, h model.HeldNotice) error {
		if h.Actionable {
			notices++
			listener.listened = false
		}
		return nil
	}
	compositionOK(t, newTestExecutor(t, f.config).ObserveHoldsForTest(t.Context(), f.request.Binding))
	w := f.config.Workflows.(*fake.Workflows).Object
	var paused []struct{ Node, UID string }
	compositionOK(t, json.Unmarshal([]byte(w.Annotations["oberth.ci/hold-pause"]), &paused))
	if notices != 2 || listener.asks != 1 || len(paused) != 2 || paused[0].UID == paused[1].UID || paused[0].Node == paused[1].Node {
		t.Fatal("wanted one wait covering both held Pods", notices, listener.asks, paused)
	}
}

func TestGoOnDispatchFailureDoesNotLiftPause(t *testing.T) {
	f := liveResume(t)
	workflows := f.config.Workflows.(*fake.Workflows)
	workflows.Object.Spec.Suspend = new(true)
	workflows.Object.Annotations["oberth.ci/hold-pause"] = `[{"node":"held","uid":"pod-held"}]`
	calls := 0
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		calls++
		if q.Command[1] != "release" || q.Command[len(q.Command)-1] != "go-on" || workflows.Object.Annotations["oberth.ci/hold-go-on"] == "" {
			t.Fatal("choice missing before release", q.Command)
		}
		return context.DeadlineExceeded
	}
	// Argo or the observer writes between the read and the first patch.
	workflows.BeforePatch = func() {
		if workflows.Patches == 1 {
			workflows.Object.ResourceVersion += "1"
		}
	}
	err := newTestExecutor(t, f.config).HoldGoOn(t.Context(), f.request.Binding, f.request.Hold)
	w := workflows.Object
	if err == nil || calls != 1 || w.Spec.Suspend == nil || !*w.Spec.Suspend || w.Annotations["oberth.ci/hold-pause"] == "" {
		t.Fatal("failed dispatch changed the pause", err, calls, w.Spec.Suspend)
	}
}

func TestObserverWithholdsActionableHoldUntilPauseIsWritten(t *testing.T) {
	f, _ := observerPauseFixture(t, observerPauseCase{listened: true})
	workflows := f.config.Workflows.(*fake.Workflows)
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	workflows.BeforePatch = func() {
		workflows.Object.ResourceVersion += "1"
	}
	reporter := f.config.Reporter.(*reportSpy)
	var opened, actionable int
	reporter.HeldFunc = func(_ context.Context, h model.HeldNotice) error {
		opened++
		return nil
	}
	reporter.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.Actionable {
			actionable++
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	rows, err := e.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if workflows.Patches != 1 || opened != 0 || actionable != 0 || slices.ContainsFunc(rows, func(h model.LiveHold) bool { return h.Actionable }) {
		t.Fatal("failed suspension exposed the hold", workflows.Patches, opened, actionable, rows)
	}
	if strings.Contains(logs.String(), "hold pause not changed") {
		t.Fatal("first write conflict warned before the next observation", logs.String())
	}
	workflows.BeforePatch = nil
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if opened == 0 || actionable == 0 || workflows.Object.Spec.Suspend == nil || !*workflows.Object.Spec.Suspend {
		t.Fatal("successful suspension did not publish the hold", opened, actionable)
	}
}

func TestObserverWarnsWhenHoldPauseWriteKeepsConflicting(t *testing.T) {
	f, _ := observerPauseFixture(t, observerPauseCase{listened: true})
	workflows := f.config.Workflows.(*fake.Workflows)
	workflows.BeforePatch = func() { workflows.Object.ResourceVersion += "1" }
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldPassesForTest(t.Context(), f.request.Binding, 2))
	if strings.Count(logs.String(), "hold pause not changed") != 1 || !strings.Contains(logs.String(), "workflow write conflict") || workflows.Object.Spec.Suspend != nil {
		t.Fatal("persistent conflict lacks a warning or changed the pause", logs.String(), workflows.Object.Spec.Suspend)
	}
}

func TestObserverWithholdsOpeningWhileResumeIsPending(t *testing.T) {
	t.Run("starting", func(t *testing.T) { checkPendingHoldOpening(t, "starting", false) })
	t.Run("missing receipt", func(t *testing.T) { checkPendingHoldOpening(t, "missing receipt", false) })
	t.Run("observer restart before receipt", func(t *testing.T) { checkPendingHoldOpening(t, "missing receipt", true) })
}

func checkPendingHoldOpening(t *testing.T, mode string, restart bool) {
	t.Helper()
	f, _ := waitObservationFixture(t, mode)
	workflows := f.config.Workflows.(*fake.Workflows)
	listener := &pauseListener{listened: true}
	f.config.HoldListeners = listener
	var notices int
	var live model.LiveHold
	rep := f.config.Reporter.(*reportSpy)
	rep.HeldFunc = func(_ context.Context, h model.HeldNotice) error {
		notices++
		listener.listened = false
		if !h.Actionable || !ownsNativeHoldPause(workflows.Object) {
			t.Error("opening woke the waiter without an actionable, suspended hold")
		}
		return nil
	}
	rep.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.State == "held" {
			live = h
		}
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	w := workflows.Object
	e.ProcessForTest(t.Context(), w.Name)
	w = workflows.Object
	wantSuspended := mode == "missing receipt"
	if !live.ResumePending() || notices != 0 {
		t.Errorf("pending hold spent its opening: %q, notices=%d", live.Reason, notices)
	}
	if listener.asks != 1 || ownsNativeHoldPause(w) != wantSuspended {
		t.Errorf("pending hold spent its opening or lost attendance: %q, notices=%d, listener=%+v, patches=%d",
			live.Reason, notices, listener, workflows.Patches)
	}
	// Attendance belongs to this held Pod even if the wait times out.
	listener.listened = false
	if restart {
		e = newTestExecutor(t, f.config)
		f.config.Cache.(*fake.Cache).WorkflowObject = w.DeepCopy()
		compositionOK(t, e.RecoverChildrenForTest(t.Context()))
		e.ProcessForTest(t.Context(), w.Name)
	}
	settleObservedHold(w, mode)
	f.config.Cache.(*fake.Cache).WorkflowObject = w.DeepCopy()
	e.ProcessForTest(t.Context(), w.Name)
	if notices != 1 || listener.asks != 1 {
		t.Fatal("settled hold lost its attended opening", live.Reason, notices, listener.asks, workflows.Patches)
	}
}

func settleObservedHold(w *wf.Workflow, mode string) {
	if mode == "starting" {
		n := w.Status.Nodes["held"]
		n.Phase = wf.NodeRunning
		w.Status.Nodes[n.ID] = n
	} else {
		delete(w.Status.Nodes, "gone")
	}
}

func TestObserverDropsProvisionalHoldThatEndsBeforeReceipt(t *testing.T) {
	f, _ := waitObservationFixture(t, "missing receipt")
	workflows := f.config.Workflows.(*fake.Workflows)
	f.config.HoldListeners = &pauseListener{listened: true}
	rep := f.config.Reporter.(*reportSpy)
	var opened, expired int
	rep.HeldFunc = func(context.Context, model.HeldNotice) error { opened++; return nil }
	rep.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		if h.State == "expired" {
			expired++
		}
		return nil
	}
	cache := f.config.Cache.(*fake.Cache)
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	w := workflows.Object
	e.ProcessForTest(t.Context(), w.Name)
	w = workflows.Object
	if w.Spec.Suspend == nil || !*w.Spec.Suspend || opened != 0 {
		t.Fatal("missing provisional pause before expiry", w.Spec.Suspend, opened)
	}
	expireHeldNode(t, f, w)
	cache.WorkflowObject = w.DeepCopy()
	e.ProcessForTest(t.Context(), w.Name)
	w = workflows.Object
	if expired == 0 || opened != 0 || w.Spec.Suspend != nil && *w.Spec.Suspend || w.Spec.Shutdown != "" || w.Annotations["oberth.ci/hold-end"] != "" {
		t.Fatal("an expiry before eligibility spent the assist", opened, expired, w.Spec.Suspend, w.Spec.Shutdown, w.Annotations)
	}
}

func expireHeldNode(t *testing.T, f *liveResumeFixture, w *wf.Workflow) {
	t.Helper()
	pod := f.pods.Object
	pod.Status.Phase = core.PodFailed
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 7}}
	n := w.Status.Nodes["held"]
	n.Phase, n.TaskResultSynced = wf.NodeFailed, new(true)
	seedTerminalReceipt(t, &n, f.request.Hold, "expired")
	n.Outputs.ExitCode = new("7")
	w.Status.Nodes[n.ID] = n
	w.ResourceVersion += "1"
}

// Lifting the pause loses the same write race; only a lift that does not
// follow on the next observation warns.
func TestObserverWarnsOnlyWhenLiftingThePauseKeepsConflicting(t *testing.T) {
	for _, conflicts := range []int{1, 2} {
		t.Run(strconv.Itoa(conflicts), func(t *testing.T) {
			f, _ := waitObservationFixture(t, "missing receipt")
			workflows, cache := f.config.Workflows.(*fake.Workflows), f.config.Cache.(*fake.Cache)
			f.config.HoldListeners = &pauseListener{listened: true}
			var logs bytes.Buffer
			f.config.Logger = slog.New(slog.NewTextHandler(&logs, nil))
			e := newTestExecutor(t, f.config)
			compositionOK(t, e.RecoverChildrenForTest(t.Context()))
			e.ProcessForTest(t.Context(), workflows.Object.Name)
			if !ownsNativeHoldPause(workflows.Object) {
				t.Fatal("fixture did not pause")
			}
			expireHeldNode(t, f, workflows.Object)
			workflows.BeforePatch = func() { workflows.Object.ResourceVersion += "1" }
			for range conflicts {
				cache.WorkflowObject = workflows.Object.DeepCopy()
				e.ProcessForTest(t.Context(), workflows.Object.Name)
			}
			if !ownsNativeHoldPause(workflows.Object) {
				t.Fatal("a conflicting write lifted the pause")
			}
			if got := strings.Count(logs.String(), "hold pause not changed"); got != conflicts-1 {
				t.Fatalf("%d conflicts logged %d warnings: %s", conflicts, got, logs.String())
			}
			workflows.BeforePatch = nil
			cache.WorkflowObject = workflows.Object.DeepCopy()
			e.ProcessForTest(t.Context(), workflows.Object.Name)
			if ownsNativeHoldPause(workflows.Object) {
				t.Fatal("the next observation did not lift the pause", logs.String())
			}
		})
	}
}

func ownsNativeHoldPause(w *wf.Workflow) bool {
	return w.Spec.Suspend != nil && *w.Spec.Suspend && w.Annotations["oberth.ci/hold-pause"] != ""
}
