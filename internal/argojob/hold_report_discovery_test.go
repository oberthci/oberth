package argojob_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
)

func TestHoldReportBackoffKeepsNewHoldActionable(t *testing.T) {
	for _, ready := range []bool{false, true} {
		t.Run(fmt.Sprintf("ready=%t", ready), func(t *testing.T) {
			f := liveResume(t)
			f.pods.Object.Status.ContainerStatuses[0].Ready = ready
			now := compositionClock()
			f.config.Now = func() time.Time { return now }
			generation, state := 1, "held"
			f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
				_, err := fmt.Fprintf(q.Err, "oberth-hold: {\"t\":%q,\"generation\":%d,\"heldSince\":%q,\"ttl\":1200,\"remaining_ms\":60000}\n", state, generation, f.request.Hold.HeldSince.Format(time.RFC3339))
				return err
			}
			reports := 0
			f.config.Reporter.(*reportSpy).HoldResultFunc = func(context.Context, model.LiveHold) error {
				reports++
				return errors.New("receipt store unavailable")
			}
			e := argojob.New(f.config)
			compositionOK(t, e.RecoverChildrenForTest(t.Context()))
			e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
			now, state = now.Add(time.Second), "rerunning"
			e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
			// The rerun fails during the two-second receipt-report backoff.
			now, state, generation = now.Add(time.Second), "held", 2
			e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			rows, err := e.LiveHolds(t.Context(), r)
			compositionOK(t, err)
			if len(rows) != 1 || rows[0].Generation != 2 || rows[0].AvailabilityUnknown || !rows[0].Actionable {
				t.Fatal("receipt backoff delayed the new actionable hold", rows)
			}
			if reports != 2 || r.Diagnostic == nil || !r.Diagnostic.HoldReportUnavailable {
				t.Fatal("discovery bypassed receipt backoff or hid its error", reports, r.Diagnostic)
			}
		})
	}
}

func TestHoldReportHydrationFailureKeepsCompletionBookkeeping(t *testing.T) {
	for _, runningPod := range []bool{false, true} {
		t.Run(fmt.Sprintf("runningPod=%t", runningPod), func(t *testing.T) {
			f := liveResume(t)
			w := f.config.Workflows.(*fake.Workflows).Object
			w.Status.Phase, w.Status.OffloadNodeStatusVersion = wf.WorkflowFailed, "snapshot-1"
			n := w.Status.Nodes[f.request.Hold.NodeID]
			n.Phase = wf.NodeFailed
			w.Status.Nodes[n.ID] = n
			if !runningPod {
				f.config.Cache.(*fake.Cache).PodObjects = nil
			}
			reads, finished := 0, 0
			f.config.OffloadedNodes = offloadedHoldNodes(func(context.Context, string, string) (wf.Nodes, error) {
				reads++
				return nil, errors.New("offload storage unavailable")
			})
			now := compositionClock()
			f.config.Now = func() time.Time { return now }
			f.config.Reporter = &reportSpy{FinishedFunc: func(context.Context, string, argojob.Observation) error {
				finished++
				return nil
			}}
			e := argojob.New(f.config)
			compositionOK(t, e.RecoverChildrenForTest(t.Context()))
			for i := 0; i <= 16; i++ {
				now = compositionClock().Add(time.Duration(i) * time.Second)
				e.ProcessForTest(t.Context(), w.Name)
			}
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			if finished != 1 || !e.TrackingForTest(w.Name) {
				t.Fatal("offloaded hold skipped finish or its evidence window", finished, e.TrackingForTest(w.Name))
			}
			if runningPod && (reads == 0 || r.Diagnostic == nil || !r.Diagnostic.HoldReportUnavailable) {
				t.Fatal("hold hydration error was hidden", reads, r.Diagnostic)
			}
			if !runningPod && reads != 0 {
				t.Fatal("terminal evidence unnecessarily hydrated hold nodes", reads)
			}
		})
	}
}

func TestHoldHydrationBurstsDoNotDelayReceiptRetry(t *testing.T) {
	f := liveResume(t)
	w := f.config.Workflows.(*fake.Workflows).Object
	w.Status.OffloadNodeStatusVersion = "snapshot-1"
	nodes := w.Status.Nodes.DeepCopy()
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	failing := true
	f.config.OffloadedNodes = offloadedHoldNodes(func(context.Context, string, string) (wf.Nodes, error) {
		if failing {
			return nil, errors.New("offload storage unavailable")
		}
		return nodes, nil
	})
	reports := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(context.Context, model.LiveHold) error {
		reports++
		return nil
	}
	e := argojob.New(f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	now = now.Add(time.Millisecond)
	for range 20 {
		e.ProcessForTest(t.Context(), w.Name)
	}
	failing = false
	now = compositionClock().Add(time.Second)
	e.ProcessForTest(t.Context(), w.Name)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if reports != 1 || r.Diagnostic != nil && r.Diagnostic.HoldReportUnavailable {
		t.Fatal("hydration bursts postponed the elapsed-time retry or kept its warning", reports, r.Diagnostic)
	}
}
