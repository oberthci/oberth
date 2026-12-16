package argojob_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	core "k8s.io/api/core/v1"
)

func TestHoldExecDoesNotWaitForSiblingFinalReceipt(t *testing.T) {
	for _, pod := range []bool{false, true} {
		t.Run(map[bool]string{false: "node", true: "pod"}[pod], func(t *testing.T) {
			f := liveResume(t)
			if pod {
				nativeHeldSiblings(t, f)
				sibling := f.config.Pods.(heldSiblings).second
				sibling.Status.Phase = core.PodSucceeded
				sibling.Status.ContainerStatuses = nil
				w := f.config.Workflows.(*fake.Workflows).Object
				n := w.Status.Nodes["other"]
				n.Phase = wf.NodeSucceeded
				w.Status.Nodes[n.ID] = n
			} else {
				changeHoldEligibility(t.Context(), t, f, "missing receipt")
			}
			f.pods.ExecFunc = actionableTransport(f, 1)
			e := newTestExecutor(t, f.config)
			execActionableHold(t, f, e)
			checkHoldActionRefusal(t, e.HoldResume(t.Context(), f.request), model.HoldRetryRemedy)
			if f.dispatches != 0 || f.writes != 0 {
				t.Fatal("inspection reran a step", f.dispatches, f.writes)
			}
		})
	}
}

func TestHoldExecReadinessReadIsBounded(t *testing.T) {
	f := liveResume(t)
	f.config.ObservationTimeout = 3 * time.Second
	f.pods.ExecFunc = func(ctx context.Context, _ argojob.ExecRequest) error { <-ctx.Done(); return ctx.Err() }
	e := newTestExecutor(t, f.config)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now() //nolint:forbidigo // synctest owns time and the status-call deadline.
		dispatched := false
		_, err := e.HoldExec(t.Context(), argojob.HoldExecRequest{Binding: f.request.Binding, Hold: f.request.Hold, Command: []string{"true"}, BeforeExec: func(context.Context) error { dispatched = true; return nil }})
		elapsed := time.Since(start) //nolint:forbidigo // synctest measures the exact fake-clock deadline.
		if err == nil || dispatched || elapsed != 3*time.Second {
			t.Fatal("unbounded readiness read or early dispatch", elapsed, dispatched, err)
		}
	})
}
