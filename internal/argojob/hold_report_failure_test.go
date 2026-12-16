package argojob_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	core "k8s.io/api/core/v1"
)

func TestHoldReportFailureDoesNotBlockNativeProgress(t *testing.T) {
	f := liveResume(t)
	second := nativeHeldSiblings(t, f)
	// Only terminal native nodes can establish loss from missing Pod evidence.
	w := f.config.Workflows.(*fake.Workflows).Object
	for id, n := range w.Status.Nodes {
		n.Phase = wf.NodeFailed
		w.Status.Nodes[id] = n
	}
	f.config.Cache.(*fake.Cache).PodObjects = nil
	f.pods.Object = nil // The authoritative API, as well as the informer, has no Pods.
	writes := 0
	owner := f.config.Runs.(*statefake.Runs)
	f.config.Progress = &progressProbe{Runs: owner, save: func(ctx context.Context, id string, p stateport.Progress) error {
		writes++
		return owner.SaveProgress(ctx, id, p)
	}}
	reports := map[string]int{}
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(_ context.Context, h model.LiveHold) error {
		reports[h.NodeID]++
		return errors.New("hold result write unavailable")
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
	steps, err := f.config.Runs.Steps(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if len(steps) == 0 || writes == 0 {
		t.Fatal("hold result refusal blocked native step progress")
	}
	if reports[f.request.Hold.NodeID] != 1 || reports[second.NodeID] != 1 {
		t.Fatal("one hold refusal blocked another hold's report", reports)
	}
}

func TestHoldReportErrorKeepsCompletionEvidenceWindow(t *testing.T) {
	for _, loss := range []bool{false, true} {
		t.Run(map[bool]string{false: "late Pod", true: "native loss cleanup"}[loss], func(t *testing.T) { checkHoldReportCompletion(t, loss) })
	}
}

func checkHoldReportCompletion(t *testing.T, loss bool) {
	t.Helper()
	f := liveResume(t)
	patch := completionCheckpoint(t, f)
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase, w.Status.Phase = wf.NodeFailed, wf.WorkflowFailed
	w.Status.Nodes[n.ID] = n
	f.config.Cache.(*fake.Cache).PodObjects = nil
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	finished := 0
	f.config.Reporter = &reportSpy{HoldResultFunc: func(context.Context, model.LiveHold) error {
		return errors.New("persistent hold reporting failure")
	}, FinishedFunc: func(context.Context, string, argojob.Observation) error { finished++; return nil }}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	name := w.Name
	e.ProcessForTest(t.Context(), name)
	// This exceeds both the old observation-count budget and the new time budget.
	for i := 1; i <= 20; i++ {
		now = compositionClock().Add(time.Duration(i) * time.Second)
		e.ProcessForTest(t.Context(), name)
	}
	if finished != 1 || !e.TrackingForTest(name) {
		t.Fatal("hold error skipped the completion evidence window", finished, e.TrackingForTest(name))
	}
	if loss {
		f.config.Workflows.(*fake.Workflows).Object = nil
		f.config.Cache.(*fake.Cache).WorkflowObject = nil
		e.ProcessForTest(t.Context(), name)
		_, err := f.config.PatchStore.Load(t.Context(), f.request.Binding.RunID, patch.Chain)
		// Durable expiry belongs to the sweep; native loss still retires tracking.
		if err != nil || e.TrackingForTest(name) {
			t.Fatal("native loss erased checkpoint or retained tracking", err)
		}
		return
	}
	// A late Pod notification must still enrich evidence before collection.
	f.config.Cache.(*fake.Cache).PodObjects = []*core.Pod{nativePod(w, n, 7)}
	e.ProcessForTest(t.Context(), name)
	nodes, err := f.config.Progress.Nodes(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if len(nodes) != 1 || nodes[0].Exit == nil || *nodes[0].Exit != 7 {
		t.Fatal("persistent hold error lost late Pod evidence", nodes)
	}
}

func TestHoldReportRetryBackoffIgnoresInformerBursts(t *testing.T) {
	f := liveResume(t)
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.Phase = wf.NodeFailed
	w.Status.Nodes[n.ID] = n
	f.config.Cache.(*fake.Cache).PodObjects = nil
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	reports := 0
	f.config.Reporter.(*reportSpy).HoldResultFunc = func(context.Context, model.LiveHold) error {
		reports++
		return errors.New("report unavailable")
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.RecoverChildrenForTest(t.Context()))
	for _, check := range []struct {
		at      time.Duration
		reports int
	}{
		{0, 1}, {time.Millisecond, 1}, {time.Second, 2}, {2 * time.Second, 2},
		{3 * time.Second, 3}, {6 * time.Second, 3}, {7 * time.Second, 4}, {14 * time.Second, 4},
		{15 * time.Second, 5}, {22 * time.Second, 5}, {23 * time.Second, 6},
	} {
		now = compositionClock().Add(check.at)
		for range 20 {
			e.ProcessForTest(t.Context(), f.request.Binding.Workflow.Name)
		}
		if reports != check.reports {
			t.Fatalf("at %s: got %d attempts, want %d", check.at, reports, check.reports)
		}
	}
}

func completionCheckpoint(t *testing.T, f *liveResumeFixture) assistpatch.State {
	t.Helper()
	patch, err := assistpatch.Empty().Fold(1, assistpatch.Capture{Changes: map[string]assistpatch.Change{"repair.txt": {File: assistpatch.File{Data: []byte("fix\n")}}}}, nil, nil)
	compositionOK(t, err)
	f.config.PatchStore = assistpatch.NewCheckpoints(filepath.Join(t.TempDir(), "patches"))
	b := f.request.Binding
	recovery := assistpatch.Recovery{Manifest: patch.Manifest(b.RunID, b.Revision.Commit, b.Workflow.UID, f.request.Hold.PodUID), Files: patch.Overlay}
	compositionOK(t, f.config.PatchStore.Save(t.Context(), assistpatch.EmptyChain(), recovery))
	_, err = f.config.PatchStore.Load(t.Context(), b.RunID, patch.Chain)
	compositionOK(t, err)
	return patch
}
