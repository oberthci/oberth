package argojob_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

func TestReview3PersistentOffloadFailureStillFinalizes(t *testing.T) {
	for _, cancelled := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled=%t", cancelled), func(t *testing.T) {
			checkPersistentOffloadFailure(t, cancelled, "error", false)
		})
	}
}

func TestHoldOffloadUnavailableGraphStillFinalizes(t *testing.T) {
	for _, mode := range []string{"error", "empty", "missing"} {
		for _, retained := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/retained=%t", mode, retained), func(t *testing.T) {
				checkPersistentOffloadFailure(t, false, mode, retained)
			})
		}
	}
}

func checkPersistentOffloadFailure(t *testing.T, cancelled bool, mode string, retained bool) {
	t.Helper()
	const count = 16
	f, w := terminalBacklog(t, count, "permanent-offload")
	now, start := f.config.Now(), f.config.Now()
	f.config.Now = func() time.Time { return now }
	gets, reads, finished, receipts := 0, 0, 0, 0
	names, _ := terminalPodNames(w)
	checked := map[string]bool{}
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		gets++
		checked[names[name].ID] = true
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	f.config.OffloadedNodes = offloadedHoldNodes(func(context.Context, string, string) (wf.Nodes, error) {
		reads++
		if mode == "empty" {
			return nil, nil
		}
		return nil, fmt.Errorf("versioned node storage permanently unavailable")
	})
	if mode == "missing" {
		f.config.OffloadedNodes = nil
	}
	spy := f.config.Reporter.(*reportSpy)
	spy.HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		receipts++
		if !checked[h.NodeID] {
			t.Error("fabricated receipt for unchecked identity", h)
		}
		return nil
	}
	spy.FinishedFunc = func(_ context.Context, _ string, o argojob.Observation) error {
		finished++
		checkOffloadVerdict(t, o, cancelled)
		return nil
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	if gets != 8 || finished != 0 {
		t.Fatal("fixture did not leave initial backlog", gets, finished)
	}
	if !retained {
		w.Status.Nodes = nil
	}
	w.Status.OffloadNodeStatusVersion = "unavailable"
	if cancelled {
		w.Spec.Shutdown = wf.ShutdownStrategyTerminate
	}
	checkOffloadSchedule(t, &finished, func(at time.Duration) {
		now = start.Add(at)
		e.ProcessForTest(t.Context(), w.Name)
		t.Logf("at=%s gets=%d reads=%d finished=%d tracking=%t", at, gets, reads, finished, e.TrackingForTest(w.Name))
	})
	if gets != 8 || receipts != 8 {
		t.Fatal("unreadable graph fabricated terminal evidence", gets, receipts)
	}
	if e.TrackingForTest(w.Name) {
		t.Fatal("completed Workflow never retired")
	}
	checkOffloadEvidence(t, f)
}

func checkOffloadSchedule(t *testing.T, finished *int, observe func(time.Duration)) {
	t.Helper()
	for _, at := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 24 * time.Second, time.Minute, 2 * time.Minute, 10 * time.Minute, time.Hour, 24 * time.Hour} {
		observe(at)
		if at < 16*time.Second && *finished != 0 {
			t.Fatal("unreadable graph skipped error grace", at, *finished)
		}
		if at >= 16*time.Second && *finished != 1 {
			t.Fatal("terminal Workflow lacks bounded verdict", at, *finished)
		}
	}
}

func checkOffloadEvidence(t *testing.T, f *liveResumeFixture) {
	t.Helper()
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if r.EvidenceComplete || r.Diagnostic == nil || !r.Diagnostic.HoldReportUnavailable {
		t.Fatal("unavailable graph lost durable incomplete diagnostic", r.EvidenceComplete, r.Diagnostic)
	}
}

func checkOffloadVerdict(t *testing.T, o argojob.Observation, cancelled bool) {
	t.Helper()
	if o.Complete || o.Diagnostic == nil || !o.Diagnostic.HoldReportUnavailable {
		t.Fatal("unavailable graph published complete or undiagnosed evidence", o)
	}
	want := stepmodel.RunFailed
	if cancelled {
		want = stepmodel.RunCancelled
	}
	if o.Status != want {
		t.Fatal("lost native terminal verdict", o.Status, want)
	}
}

func TestHoldOffloadCheckedGraphDoesNotNeedHydration(t *testing.T) {
	f, w := terminalBacklog(t, 8, "checked-offload")
	f.config.Pods = terminalLookupPods{Pods: f.pods, get: func(name string) (*core.Pod, error) {
		return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "pods"}, name)
	}}
	f.config.OffloadedNodes = offloadedHoldNodes(func(context.Context, string, string) (wf.Nodes, error) {
		t.Fatal("attempted terminal work unnecessarily hydrated hold nodes")
		return nil, nil
	})
	finished := 0
	spy := f.config.Reporter.(*reportSpy)
	spy.HoldResultFunc = func(context.Context, model.LiveHold) error { return nil }
	spy.FinishedFunc = func(context.Context, string, argojob.Observation) error { finished++; return nil }
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), w.Name)
	if finished != 1 || !e.TrackingForTest(w.Name) {
		t.Fatal("fixture did not complete initial scan", finished)
	}
	w.Status.Nodes = nil
	w.Status.OffloadNodeStatusVersion = "unavailable"
	e.ProcessForTest(t.Context(), w.Name)
	if finished != 1 {
		t.Fatal("completed Workflow republished verdict", finished)
	}
}
