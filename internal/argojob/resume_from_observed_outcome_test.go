package argojob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	kexec "k8s.io/client-go/util/exec"
)

func TestReviewFromStepPreHoldThenPass(t *testing.T)   { reviewFromStepObservedOutcome(t, true, true) }
func TestReviewFromStepNoPreHoldThenPass(t *testing.T) { reviewFromStepObservedOutcome(t, false, true) }
func TestReviewFromStepPreHoldThenFailure(t *testing.T) {
	reviewFromStepObservedOutcome(t, true, false)
}

func reviewFromStepObservedOutcome(t *testing.T, preHold, passed bool) {
	s, native, id := newArmedUpstreamOutcomeFixture(t)
	w := native.Object
	svc := conditionalService(t, s, s)
	p := freshOutcomeTestPod(w)
	cache := &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{p}}
	probes, closed := 0, 0
	config := argojob.Config{Runs: s, Progress: s, Workflows: native, Cache: cache, Now: compositionClock,
		Pods: &nativefake.Pods{ExecFunc: func(context.Context, argojob.ExecRequest) error {
			probes++
			return kexec.CodeExitError{Code: 122}
		}},
		Reporter: &reportSpy{HoldResultFunc: func(ctx context.Context, h model.LiveHold) error {
			if h.State == "closed" {
				closed++
				requireReplacementAssociation(t, h, string(w.UID))
			}
			return svc.ObserveHold(ctx, h)
		}, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		}},
	}
	observer := newTestExecutor(t, config)
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	if preHold {
		observer.ProcessForTest(t.Context(), w.Name)
	}
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	if preHold && (probes != 1 || closed != 1) {
		t.Fatalf("pre-hold observation not exercised: probes=%d closed=%d", probes, closed)
	}
	t.Logf("after fresh command starts: outcome=%s", r.Assistance.Cycles[0].Outcome)
	if preHold && r.Assistance.Cycles[0].Outcome != "open" {
		t.Errorf("nonterminal replacement closed accepted cycle: %s", r.Assistance.Cycles[0].Outcome)
	}
	wantRun, wantOutcome := finishOutcomeTest(w, passed)
	cache.PodObjects = nil
	observer.ProcessForTest(t.Context(), w.Name)
	r, err = s.Run(t.Context(), id)
	compositionOK(t, err)
	requireUpstreamOutcome(t, r, wantRun, wantOutcome)
	if passed {
		stats, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: time.Unix(0, 0), Until: compositionClock().Add(time.Hour)})
		compositionOK(t, err)
		checkFromStepVelocity(t, stats.Totals)
	}
}

func TestReviewFromStepFailsBeforeOriginalNode(t *testing.T) {
	s, native, id := newArmedUpstreamOutcomeFixture(t)
	w := native.Object
	freshUpstreamNative(w, wf.NodeFailed)
	root := w.Status.Nodes[w.Name]
	root.Phase, root.FinishedAt = wf.NodeFailed, meta.NewTime(compositionClock().Add(5*time.Second))
	w.Status.Nodes[root.ID] = root
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowFailed, root.FinishedAt
	svc := conditionalService(t, s, s)
	c := argojob.Config{Runs: s, Progress: s, Workflows: native, Pods: &nativefake.Pods{}, Cache: &nativefake.Cache{WorkflowObject: w}, Now: compositionClock,
		Reporter: &reportSpy{HoldResultFunc: svc.ObserveHold, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		}},
	}
	observer := newTestExecutor(t, c)
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	observer.ProcessForTest(t.Context(), w.Name)
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	requireUpstreamOutcome(t, r, stepmodel.RunFailed, "failed")
}

func newArmedUpstreamOutcomeFixture(t *testing.T) (*store.Store, *nativefake.Workflows, string) {
	t.Helper()
	s, native, id, _ := newUpstreamLifecycleFixture(t, nativebinding.Preparation{Assist: true, HelperImage: "oberth.ci/helper:1"})
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	if !r.Admission.Plan.Entries[0].HoldArmed {
		t.Fatal("outcome fixture is not armed")
	}
	return s, native, id
}

func freshOutcomeTestPod(w *wf.Workflow) *core.Pod {
	for key, n := range w.Status.Nodes {
		if key == "test" {
			continue
		}
		n.StartedAt, n.FinishedAt = meta.NewTime(time.Unix(200, 0)), meta.NewTime(time.Unix(210, 0))
		n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		w.Status.Nodes[key] = n
	}
	n := w.Status.Nodes["test"]
	n.StartedAt, n.FinishedAt, n.Outputs = meta.NewTime(time.Unix(220, 0)), meta.Time{}, nil
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 0)
	p.UID = "fresh-test"
	p.Status.Phase = core.PodRunning
	p.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	p.Status.ContainerStatuses[0].Ready = false
	return p
}

func finishOutcomeTest(w *wf.Workflow, passed bool) (stepmodel.RunStatus, string) {
	for key, n := range w.Status.Nodes {
		n.Phase = wf.NodeSucceeded
		if key == "test" {
			n.FinishedAt = meta.NewTime(time.Unix(230, 0))
		}
		n.Outputs = &wf.Outputs{ExitCode: new("0")}
		w.Status.Nodes[key] = n
	}
	w.Status.Phase, w.Status.FinishedAt = wf.WorkflowSucceeded, meta.NewTime(compositionClock())
	wantRun, wantOutcome := stepmodel.RunPassed, "passed"
	if !passed {
		n := w.Status.Nodes["test"]
		n.Phase, n.Outputs = wf.NodeFailed, &wf.Outputs{ExitCode: new("7")}
		w.Status.Nodes[n.ID] = n
		w.Status.Phase = wf.WorkflowFailed
		wantRun, wantOutcome = stepmodel.RunFailed, "failed"
	}
	return wantRun, wantOutcome
}

func requireUpstreamOutcome(t *testing.T, r stateport.Run, wantRun stepmodel.RunStatus, wantOutcome string) {
	t.Helper()
	if r.Status != wantRun || r.Assistance.Cycles[0].Outcome != wantOutcome {
		t.Fatalf("upstream retry outcome: run=%s cycle=%s; want %s/%s", r.Status, r.Assistance.Cycles[0].Outcome, wantRun, wantOutcome)
	}
	if len(r.Assistance.Cycles) != 1 || r.Assistance.Cycles[0].Exit == nil {
		t.Fatal("retry lost its single accepted cycle or exit", r.Assistance.Cycles)
	}
	wantExit := 0
	if wantOutcome == "failed" {
		wantExit = 7
	}
	if *r.Assistance.Cycles[0].Exit != wantExit {
		t.Fatal("retry lost native exit", r.Assistance.Cycles)
	}
}

func TestReviewFromStepHeldFailure(t *testing.T) {
	for _, step := range []string{"test", "gen"} {
		t.Run(step, func(t *testing.T) { checkUpstreamHeldFailure(t, step) })
	}
}

func checkUpstreamHeldFailure(t *testing.T, step string) {
	t.Helper()
	s, native, id := newArmedUpstreamOutcomeFixture(t)
	w := native.Object
	p := freshOutcomeTestPod(w)
	if step == "gen" {
		p = freshUpstreamNative(w, wf.NodeRunning)
		p.Status.ContainerStatuses = []core.ContainerStatus{{Name: "main", State: core.ContainerState{Running: &core.ContainerStateRunning{}}}}
	}
	svc := conditionalService(t, s, s)
	var logs bytes.Buffer
	c := argojob.Config{Logger: slog.New(slog.NewTextHandler(&logs, nil)), Runs: s, Progress: s, Workflows: native, Now: compositionClock, Cache: &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{p}}, Pods: outcomePods(p, heldOutcomeReply), Reporter: &reportSpy{HoldResultFunc: svc.ObserveHold}}
	observer := newTestExecutor(t, c)
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	observer.ProcessForTest(t.Context(), w.Name)
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	requireUpstreamOutcome(t, r, stepmodel.RunRunning, "failed")
	if strings.Contains(logs.String(), "level=ERROR") {
		t.Fatal("held observation failed", logs.String())
	}
}

func TestReviewFromStepPassedProducerKeepsCycleOpen(t *testing.T) {
	s, native, id := newArmedUpstreamOutcomeFixture(t)
	w := native.Object
	freshUpstreamNative(w, wf.NodeSucceeded)
	svc := conditionalService(t, s, s)
	observer := newTestExecutor(t, argojob.Config{Runs: s, Progress: s, Workflows: native, Pods: &nativefake.Pods{}, Cache: &nativefake.Cache{WorkflowObject: w}, Now: compositionClock, Reporter: &reportSpy{HoldResultFunc: svc.ObserveHold}})
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	observer.ProcessForTest(t.Context(), w.Name)
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	if r.Assistance.Cycles[0].Outcome != "open" {
		t.Fatal("producer pass finished its consumer's cycle", r.Assistance.Cycles)
	}
}

func outcomePods(p *core.Pod, exec func(context.Context, argojob.ExecRequest) error) terminalLookupPods {
	return terminalLookupPods{Pods: &nativefake.Pods{Object: p, ExecFunc: exec}, get: func(name string) (*core.Pod, error) {
		if name == p.Name {
			return p.DeepCopy(), nil
		}
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
}

func heldOutcomeReply(_ context.Context, q argojob.ExecRequest) error {
	if _, err := fmt.Fprint(q.Err, "oberth-hold: "); err != nil {
		return err
	}
	return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": 1, "heldSince": compositionClock(), "offered_at": compositionClock(), "ttl": 1200, "remaining_ms": 1200000, "original_exit": 7})
}

func requireReplacementAssociation(t *testing.T, h model.LiveHold, uid string) {
	t.Helper()
	if h.RestartCycle != 1 || h.NativeUID != uid || h.PodUID != "fresh-test" {
		t.Fatal("replacement lost accepted marker association", h)
	}
}

func TestReviewFromStepBackoffKeepsReplacementAssociation(t *testing.T) {
	s, native, id := newArmedUpstreamOutcomeFixture(t)
	w := native.Object
	p := freshOutcomeTestPod(w)
	svc := conditionalService(t, s, s)
	now := compositionClock()
	held := false
	c := argojob.Config{Runs: s, Progress: s, Workflows: native, Now: func() time.Time { return now }, Cache: &nativefake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{p}}, Pods: outcomePods(p, func(ctx context.Context, q argojob.ExecRequest) error {
		if held {
			return heldOutcomeReply(ctx, q)
		}
		return kexec.CodeExitError{Code: 122}
	}), Reporter: &reportSpy{HoldResultFunc: func(ctx context.Context, h model.LiveHold) error {
		if err := svc.ObserveHold(ctx, h); err != nil {
			return err
		}
		if h.State == "closed" {
			return errors.New("report acknowledgement unavailable")
		}
		return nil
	}}}
	observer := newTestExecutor(t, c)
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	observer.ProcessForTest(t.Context(), w.Name)
	// A Ready transition makes discovery due while result writes still cool down.
	held = true
	now = now.Add(100 * time.Millisecond)
	p.Status.ContainerStatuses[0].Ready = true
	observer.ProcessForTest(t.Context(), w.Name)
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	if r.Assistance.Cycles[0].Outcome != "open" {
		t.Fatal("backoff did not retain accepted cycle", r.Assistance.Cycles)
	}
	rows, err := observer.LiveHolds(t.Context(), r)
	compositionOK(t, err)
	if len(rows) != 1 {
		t.Fatal("held snapshot missing during report backoff", rows)
	}
	requireReplacementAssociation(t, rows[0], string(w.UID))
	compositionOK(t, svc.ReconcileHold(t.Context(), rows[0]))
	r, err = s.Run(t.Context(), id)
	compositionOK(t, err)
	requireUpstreamOutcome(t, r, stepmodel.RunRunning, "failed")
}
