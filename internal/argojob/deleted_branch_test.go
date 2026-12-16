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
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	servicefake "github.com/oberthci/oberth/internal/service/contracttest"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/store"
	"github.com/oberthci/oberth/internal/testwait"
)

func deletedBranchFixture(t *testing.T) (*store.Store, argojob.Config, *fake.Workflows, stateport.BranchDeletion) {
	t.Helper()
	s := compositionStore(t)
	r := requestForProgress()
	registerCompositionRepository(t, s, r.Repo)
	p := compositionAdmission(t, "deleted-run", r)
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
	compositionOK(t, err)
	native := &fake.Workflows{}
	c := argojob.Config{Workflows: native, Runs: s, Progress: s, Now: compositionClock, Reporter: &reportSpy{}}
	_, err = newTestExecutor(t, c).Create(t.Context(), p)
	compositionOK(t, err)
	r.ReceiveID, r.PreviousSHA, r.ObjectSHA, r.CommitSHA = "deletion", r.ObjectSHA, "", nil
	d := stateport.BranchDeletion{Request: r, Publication: model.Publication{ID: "delete-topic", Repo: r.Repo, Ref: r.Ref, Actor: r.Actor.Identity, PreviousSHA: new(r.PreviousSHA)}}
	return s, c, native, d
}

func deletionBatch(d stateport.BranchDeletion) stateport.BatchAcceptance {
	return stateport.BatchAcceptance{ReceiveID: d.Request.ReceiveID, Repository: d.Request.Repo, Actor: d.Request.Actor, Deletions: []stateport.BranchDeletion{d}}
}

func TestDeletedBranchDeliversNativeCancellationAfterCommit(t *testing.T) {
	for _, running := range []bool{false, true} {
		t.Run(map[bool]string{false: "queued", true: "running"}[running], func(t *testing.T) {
			checkDeletedBranchDelivery(t, running)
		})
	}
}

func checkDeletedBranchDelivery(t *testing.T, running bool) {
	t.Helper()
	s, c, native, d := deletedBranchFixture(t)
	if running {
		n := nativeNode(native.Object.Name, "build", wf.NodeRunning, 1)
		native.Object.Status.Phase, native.Object.Status.Nodes = wf.WorkflowRunning, wf.Nodes{n.ID: n}
	}
	e := newTestExecutor(t, c)
	stopped := make(chan error, 1)
	svc := conditionalService(t, s, s, func(cfg *service.Config) {
		cfg.Exec = servicefake.ExecFuncs{CancelFunc: func(ctx context.Context, r stateport.Run, force bool) error {
			if r.Status != stepmodel.RunCancelled || r.DisplayReason != stateport.ReasonBranchDeleted {
				return errors.New("native stop preceded deletion commit")
			}
			b, _, err := e.Find(ctx, r)
			if err != nil {
				return err
			}
			err = e.Stop(ctx, b)
			stopped <- err
			return err
		}}
	})
	_, err := svc.Accept(t.Context(), deletionBatch(d))
	compositionOK(t, err)
	wait, cancel := testwait.Context(t)
	defer cancel()
	select {
	case err = <-stopped:
		compositionOK(t, err)
	case <-wait.Done():
		t.Fatal("native stop was not delivered", wait.Err())
	}
	compositionOK(t, svc.Shutdown(t.Context()))
	want := wf.ShutdownStrategyTerminate
	if running {
		want = wf.ShutdownStrategyStop
	}
	if native.Patches != 1 || native.Object.Spec.Shutdown != want {
		t.Fatal("deleted branch left its Workflow running", native.Patches, native.Object.Spec.Shutdown)
	}
}

func TestDeletedBranchRestartReplaysStopAndKeepsVerdict(t *testing.T) {
	s, c, native, d := deletedBranchFixture(t)
	_, err := s.AcceptBatch(t.Context(), deletionBatch(d))
	compositionOK(t, err)
	c.Cache = &fake.Cache{WorkflowObject: native.Object}
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), native.Object.Name)
	if native.Object.Spec.Shutdown != wf.ShutdownStrategyTerminate {
		t.Fatal("restart lost the durable stop obligation")
	}
	svc := conditionalService(t, s, s)
	compositionOK(t, svc.Finished(t.Context(), service.FinishedRun{RunID: "deleted-run", Status: stepmodel.RunPassed}))
	r, err := s.Run(t.Context(), "deleted-run")
	compositionOK(t, err)
	if r.Status != stepmodel.RunCancelled || r.DisplayReason != stateport.ReasonBranchDeleted {
		t.Fatal("native completion replaced the deletion verdict", r.Status, r.DisplayReason)
	}
}

func TestDeletedBranchUnavailableClusterRetriesOnObserverQueue(t *testing.T) {
	s, c, native, d := deletedBranchFixture(t)
	_, err := s.AcceptBatch(t.Context(), deletionBatch(d))
	compositionOK(t, err)
	c.Cache = &fake.Cache{WorkflowObject: native.Object}
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	native.GetError = errors.New("cluster unavailable")
	e.ProcessForTest(t.Context(), native.Object.Name)
	if e.RVStopRetriesForTest(native.Object.Name) != 1 {
		t.Fatal("failed stop lost its existing observation wake-up")
	}
	e.ProcessForTest(t.Context(), native.Object.Name)
	if e.RVStopRetriesForTest(native.Object.Name) != 2 {
		t.Fatal("successful observation reset stop backoff")
	}
	native.GetError = nil
	e.ProcessForTest(t.Context(), native.Object.Name)
	if native.Object.Spec.Shutdown != wf.ShutdownStrategyTerminate {
		t.Fatal("recovered cluster did not receive Stop")
	}
}

func TestDeletedBranchAcceptanceDoesNotWaitForCluster(t *testing.T) {
	s, _, _, d := deletedBranchFixture(t)
	synctest.Test(t, func(t *testing.T) {
		entered := make(chan struct{})
		svc := conditionalService(t, s, s, func(c *service.Config) {
			c.OnError = func(error) {}
			c.Exec = servicefake.ExecFuncs{CancelFunc: func(ctx context.Context, _ stateport.Run, _ bool) error {
				close(entered)
				<-ctx.Done()
				return ctx.Err()
			}}
		})
		started := time.Now() //nolint:forbidigo // synctest owns this clock.
		_, err := svc.Accept(t.Context(), deletionBatch(d))
		compositionOK(t, err)
		if !time.Now().Equal(started) { //nolint:forbidigo // synctest owns this clock.
			t.Fatal("deletion waited for cluster access")
		}
		synctest.Wait()
		select {
		case <-entered:
		default:
			t.Fatal("no native stop was attempted")
		}
		compositionOK(t, svc.Shutdown(t.Context()))
	})
}

func TestDeletedBranchDeliversOnlyThisReceiptsStops(t *testing.T) {
	s, _, _, d := deletedBranchFixture(t)
	_, err := s.AcceptBatch(t.Context(), deletionBatch(d))
	compositionOK(t, err)
	r := requestForProgress()
	r.ReceiveID = "recreated"
	p := compositionAdmission(t, "recreated-run", r)
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: r.ReceiveID, Repository: r.Repo, Actor: r.Actor, Runs: []stateport.Acceptance{{Request: r, Prepared: p}}})
	compositionOK(t, err)
	synctest.Test(t, func(t *testing.T) {
		stopped := make(chan string, 2)
		svc := conditionalService(t, s, s, func(c *service.Config) {
			c.Exec = servicefake.ExecFuncs{CancelFunc: func(_ context.Context, r stateport.Run, _ bool) error { stopped <- r.ID; return nil }}
		})
		d.Request.ReceiveID, d.Publication.ID = "delete-recreated", "delete-recreated"
		_, err = svc.Accept(t.Context(), deletionBatch(d))
		compositionOK(t, err)
		synctest.Wait()
		select {
		case id := <-stopped:
			if id != "recreated-run" {
				t.Fatal("old deletion was redelivered", id)
			}
		default:
			t.Fatal("receipt did not deliver its fresh stop")
		}
		compositionOK(t, svc.Shutdown(t.Context()))
		if len(stopped) != 0 {
			t.Fatal("receipt stopped an older run")
		}
	})
}
