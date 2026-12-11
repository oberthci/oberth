package argojob_test

import (
	"context"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	nativefake "github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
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
	for key, n := range w.Status.Nodes {
		if key == "test" {
			continue
		}
		n.StartedAt, n.FinishedAt = meta.NewTime(time.Unix(200, 0)), meta.NewTime(time.Unix(210, 0))
		n.Phase, n.Outputs = wf.NodeSucceeded, &wf.Outputs{ExitCode: new("0")}
		w.Status.Nodes[key] = n
	}
	n := w.Status.Nodes["test"]
	n.StartedAt = meta.NewTime(time.Unix(220, 0))
	w.Status.Nodes[n.ID] = n
	p := nativePod(w, n, 0)
	p.UID = "fresh-test"
	p.Status.Phase = core.PodRunning
	p.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	p.Status.ContainerStatuses[0].Ready = false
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
			}
			return svc.ObserveHold(ctx, h)
		}, FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		}},
	}
	observer := argojob.New(config)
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
	cache.PodObjects = nil
	observer.ProcessForTest(t.Context(), w.Name)
	r, err = s.Run(t.Context(), id)
	compositionOK(t, err)
	if r.Status != wantRun || r.Assistance.Cycles[0].Outcome != wantOutcome {
		t.Fatalf("retry after fresh pre-hold command: run=%s cycle=%s; want %s/%s", r.Status, r.Assistance.Cycles[0].Outcome, wantRun, wantOutcome)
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
	observer := argojob.New(c)
	compositionOK(t, observer.RecoverChildrenForTest(t.Context()))
	observer.ProcessForTest(t.Context(), w.Name)
	r, err := s.Run(t.Context(), id)
	compositionOK(t, err)
	if r.Status != stepmodel.RunFailed || r.Assistance.Cycles[0].Outcome != "failed" {
		t.Fatalf("upstream attempt failed before held node was recreated: run=%s cycle=%s; want failed/failed", r.Status, r.Assistance.Cycles[0].Outcome)
	}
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
