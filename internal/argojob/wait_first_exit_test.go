package argojob_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The wait container may fail while the command still runs. Its code is then
// not saved as the command's exit, so the command's own exit can follow.
func TestWaitFailedBeforeCommandEndKeepsCommandExitAndFinishesRun(t *testing.T) {
	for _, armed := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "armed"}[armed], func(t *testing.T) {
			checkWaitFailedFirst(t, armed)
		})
	}
}

func checkWaitFailedFirst(t *testing.T, armed bool) {
	t.Helper()
	p, _, native := fixture(t, nativebinding.Preparation{Assist: armed, HelperImage: "example.test/helper:1"})
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	r := requestForProgress()
	r.Assist = new(armed)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
	compositionOK(t, err)
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Pods: &fake.Pods{}, Now: compositionClock}
	b, err := newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode("one", "", wf.NodeRunning, 1)
	n.Name, n.FinishedAt = w.Name, meta.Time{}
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	pod := nativePod(w, n, 0)
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	pod.Status.ContainerStatuses = append(pod.Status.ContainerStatuses, core.ContainerStatus{Name: "wait", State: core.ContainerState{Terminated: &core.ContainerStateTerminated{ExitCode: 64, Message: "connection refused"}}})
	c.Cache = &fake.Cache{WorkflowObject: w, PodObjects: []*core.Pod{pod}}
	c.Reporter = &reportSpy{FinishedFunc: func(context.Context, string, argojob.Observation) error {
		t.Error("running workflow finished before the command ended")
		return nil
	}}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c.Progress = cancelAfterRestartEvidence{Store: s, cancel: cancel}
		if err := newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal("running observation did not persist", err)
		}
	})
	before, err := s.Nodes(t.Context(), b.RunID)
	compositionOK(t, err)
	if len(before) != 1 || before[0].Exit != nil || before[0].Status != stepmodel.StepRunning {
		t.Fatal("wait code saved as the exit of a running command", before)
	}
	w.Status.Phase, n.Phase = wf.WorkflowError, wf.NodeError
	n.FinishedAt, n.Message = meta.NewTime(time.Unix(2, 0)), "wait: Error (exit code 64): connection refused"
	w.Status.Nodes[n.ID] = n
	pod.Status.ContainerStatuses[0].State = core.ContainerState{Terminated: &core.ContainerStateTerminated{}}
	svc := conditionalService(t, s, s)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		c.Progress = cancelAfterStopEvidence{Store: s, cancel: cancel}
		c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		}}
		if err := newTestExecutor(t, c).Run(ctx); !errors.Is(err, context.Canceled) {
			t.Fatal("command exit after a failed wait was refused", err)
		}
	})
	before[0].Exit = new(0)
	assertFailedWaitNode(t, s, b.RunID, before[0])
	assertFailedWaitRun(t, s, b.RunID)
}
