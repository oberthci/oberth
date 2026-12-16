package argojob_test

import (
	"context"
	"errors"
	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"testing/synctest"
	"time"
)

func TestReviewEndedChildRetainsSourceRefusal(t *testing.T) {
	checkEndedChildRetainsSourceRefusal(t, false)
}

func TestCancelEndedScheduledChildRetainsSourceRefusal(t *testing.T) {
	checkEndedChildRetainsSourceRefusal(t, true)
}

func checkEndedChildRetainsSourceRefusal(t *testing.T, userCancel bool) {
	t.Helper()
	f := newChildFixture(t)
	f.kept.err = publicerr.New(publicerr.Forbidden, "recorded source is gone", "Push again.", nil)
	f.child.Status.Phase = wf.WorkflowSucceeded
	c := f.executorConfig()
	c.Workflows = &fake.Workflows{Object: f.child.DeepCopy()}
	c.Cache = &fake.Cache{WorkflowObject: f.child}
	var got []argojob.Observation
	stop := func() {}
	svc := conditionalService(t, f.s, f.s)
	c.Reporter = &reportSpy{FinishedFunc: func(ctx context.Context, id string, o argojob.Observation) error {
		got = append(got, o)
		return stopObserverAfterCommit(svc.Finished(ctx, service.FinishedRun{RunID: id, Status: o.Status, NativePhase: &o.Phase, Reason: o.Reason, Detail: o.Detail, Failure: o.Failure}), stop)
	}}
	e := newTestExecutor(t, c)
	compositionOK(t, e.RecordChildForTest(t.Context(), f.child))
	if userCancel {
		run, err := f.s.Run(t.Context(), f.child.Name)
		compositionOK(t, err)
		_, err = f.s.Cancel(t.Context(), stateport.Action{Actor: "operator"}, stateport.RunCancellation{ID: run.ID, Revision: run.Revision})
		compositionOK(t, err)
		proof, err := f.s.ChildProof(t.Context(), run.ID)
		compositionOK(t, err)
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			stop = cancel
			// A fresh observer has no queued child notice to rescue cancellation.
			e = newTestExecutor(t, c)
			compositionOK(t, e.Cancel(ctx, proof.Run, false))
			if err := e.Run(ctx); !errors.Is(err, context.Canceled) {
				t.Fatal("cancelled child did not finish", err)
			}
		})
	} else {
		e.ProcessForTest(t.Context(), f.child.Name)
	}
	if len(got) != 1 {
		t.Fatal("terminal report missing", got)
	}
	t.Logf("reported status=%s reason=%q detail=%q", got[0].Status, got[0].Reason, got[0].Detail)
	run, err := f.s.Run(t.Context(), f.child.Name)
	compositionOK(t, err)
	t.Logf("persisted status=%s reason=%q", run.Status, run.DisplayReason)
	if got[0].Status != stepmodel.RunFailed || got[0].Reason != "source retention refused" || run.Status != stepmodel.RunFailed || run.DisplayReason != got[0].Reason {
		t.Fatal("lost source refusal", got[0].Status, got[0].Reason)
	}
}
