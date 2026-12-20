package argojob_test

import (
	"context"
	"encoding/json"
	"slices"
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
	name            string
	listened, block bool
	want            bool
}

// The native observer's hold pass is what pauses a held run: only for an
// actionable hold of a run an agent listens to (#2618).
func TestObserverPausesAHeldRunOnlyWhenAnAgentListens(t *testing.T) {
	for _, c := range []observerPauseCase{
		{"agent listens", true, false, true},
		{"nobody listens", false, false, false},
		{"server refuses the resume", true, true, false},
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
			if !c.block && !askedFirst {
				t.Fatal("listener asked after the held notice woke it")
			}
			w := f.config.Workflows.(*fake.Workflows).Object
			paused := w.Spec.Suspend != nil && *w.Spec.Suspend && w.Annotations["oberth.ci/hold-pause"] != ""
			if paused != c.want {
				t.Fatal("hold pause", c.name, paused, w.Spec.Suspend, w.Annotations)
			}
			if c.block && listener.asks != 0 {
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
	if c.block {
		f = blockedHoldFixture(t, model.HoldSecretStepReason)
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
	err := newTestExecutor(t, f.config).HoldGoOn(t.Context(), f.request.Binding, f.request.Hold)
	w := workflows.Object
	if err == nil || calls != 1 || w.Spec.Suspend == nil || !*w.Spec.Suspend || w.Annotations["oberth.ci/hold-pause"] == "" {
		t.Fatal("failed dispatch changed the pause", err, calls, w.Spec.Suspend)
	}
}

func TestObserverWithholdsActionableHoldUntilPauseIsWritten(t *testing.T) {
	f, _ := observerPauseFixture(t, observerPauseCase{listened: true})
	workflows := f.config.Workflows.(*fake.Workflows)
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
	workflows.BeforePatch = nil
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if opened == 0 || actionable == 0 || workflows.Object.Spec.Suspend == nil || !*workflows.Object.Spec.Suspend {
		t.Fatal("successful suspension did not publish the hold", opened, actionable)
	}
}

func TestObserverWithholdsOpeningWhileResumeIsPending(t *testing.T) {
	for _, mode := range []string{"starting", "missing receipt"} {
		t.Run(mode, func(t *testing.T) {
			f, _ := waitObservationFixture(t, mode)
			workflows := f.config.Workflows.(*fake.Workflows)
			listener := &pauseListener{listened: true}
			f.config.HoldListeners = listener
			var notices []model.HeldNotice
			var live model.LiveHold
			rep := f.config.Reporter.(*reportSpy)
			rep.HeldFunc = func(_ context.Context, h model.HeldNotice) error {
				notices = append(notices, h)
				listener.listened = false
				if w := workflows.Object; h.Actionable && (w.Spec.Suspend == nil || !*w.Spec.Suspend) {
					t.Error("opening woke the waiter before the run was suspended")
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
			if !live.ResumePending() || len(notices) != 0 || !listener.listened || listener.asks != 1 || workflows.Patches != 0 {
				t.Errorf("pending hold spent its opening or lost attendance: %q, notices=%d, listener=%+v, patches=%d",
					live.Reason, len(notices), listener, workflows.Patches)
			}
			// Attendance belongs to this held Pod even if the wait times out.
			listener.listened = false
			if mode == "starting" {
				n := w.Status.Nodes["held"]
				n.Phase = wf.NodeRunning
				w.Status.Nodes[n.ID] = n
			} else {
				delete(w.Status.Nodes, "gone")
			}
			f.config.Cache.(*fake.Cache).WorkflowObject = w.DeepCopy()
			e.ProcessForTest(t.Context(), w.Name)
			if !live.Actionable || len(notices) != 1 || !notices[0].Actionable || listener.asks != 1 || workflows.Patches != 1 {
				t.Fatal("settled hold lost its attended opening", live.Reason, notices, listener.asks, workflows.Patches)
			}
		})
	}
}
