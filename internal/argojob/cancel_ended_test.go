package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
)

func TestCancelEndedWorkflowRestoresDurableFinish(t *testing.T) {
	t.Parallel()
	for _, phase := range []wf.WorkflowPhase{wf.WorkflowSucceeded, wf.WorkflowFailed, wf.WorkflowError} {
		for _, force := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/terminate=%t", phase, force), func(t *testing.T) {
				checkCancelEndedWorkflow(t, phase, force)
			})
		}
	}
}

func checkCancelEndedWorkflow(t *testing.T, phase wf.WorkflowPhase, force bool) {
	t.Helper()
	p, _, native := fixture(t)
	s := compositionStore(t)
	registerCompositionRepository(t, s, p.View().Repository)
	r := requestForProgress()
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
	compositionOK(t, err)
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock}
	b, err := argojob.New(c).Create(t.Context(), p)
	compositionOK(t, err)
	w := native.Object
	n := nativeNode("one", "", wf.NodeRunning, 1)
	n.Name = w.Name
	w.Status.Phase, w.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	cache := &fake.Cache{WorkflowObject: w}
	c.Cache = cache
	svc := conditionalService(t, s, s)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		ready := make(chan struct{}, 1)
		c.Progress = &endedCancelProgress{Store: s, ready: ready, cancel: cancel}
		c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
			return svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure})
		}}
		e := argojob.New(c)
		done := make(chan error, 1)
		go func() { done <- e.Run(ctx) }()
		select {
		case <-ready:
		case <-ctx.Done():
			t.Fatal("observer did not persist running evidence", ctx.Err())
		}
		synctest.Wait()
		// Model a retired observer and a workflow that already ended. No native
		// change callback or process restart may rescue this cancellation.
		e.Untrack(w.Name)
		w.Status.Phase, n.Phase = phase, wf.NodeFailed
		n.Outputs = &wf.Outputs{ExitCode: new("7")}
		want := stepmodel.RunFailed
		if phase == wf.WorkflowSucceeded {
			n.Phase, n.Outputs.ExitCode, want = wf.NodeSucceeded, new("0"), stepmodel.RunPassed
		}
		w.Status.Nodes[n.ID] = n
		before := w.DeepCopy()
		run, err := s.Run(ctx, b.RunID)
		compositionOK(t, err)
		_, err = s.Cancel(ctx, stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: run.ID, Revision: run.Revision, Terminate: force})
		compositionOK(t, err)
		if force {
			err = e.Terminate(ctx, b)
		} else {
			err = e.Stop(ctx, b)
		}
		compositionOK(t, err)
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatal("cancel did not restore terminal observation", err)
		}
		run, err = s.Run(t.Context(), b.RunID)
		compositionOK(t, err)
		if run.Status != want || run.FinishedAt == nil || !run.EvidenceComplete || native.Patches != 0 || !reflect.DeepEqual(before, native.Object) {
			t.Fatal("late cancellation lost native verdict or changed the workflow", run.Status, run.FinishedAt, native.Patches)
		}
	})
}

type endedCancelProgress struct {
	*store.Store
	ready  chan struct{}
	cancel context.CancelFunc
}

func (s *endedCancelProgress) PutNodes(ctx context.Context, a stateport.Action, b stateport.NodeBatch) error {
	err := s.Store.PutNodes(ctx, a, b)
	if err == nil {
		select {
		case s.ready <- struct{}{}:
		default:
		}
	}
	return err
}

func (s *endedCancelProgress) CompleteEvidence(ctx context.Context, a stateport.Action, c stateport.EvidenceCompletion) error {
	return stopObserverAfterCommit(s.Store.CompleteEvidence(ctx, a, c), s.cancel)
}
