package argojob_test

import (
	"context"
	"slices"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	statefake "github.com/oberthci/oberth/internal/stateport/fake"
	"github.com/oberthci/oberth/internal/stepmodel"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Four independent DAG cells: the first holds at 10s; siblings end at 20/30/40s.
func heldMatrix(t *testing.T) (*liveResumeFixture, func(time.Duration)) {
	t.Helper()
	f := liveResume(t)
	for _, name := range []string{"other", "third", "fourth"} {
		nativeHeldSibling(t, f, name)
	}
	siblings := f.config.Pods.(heldSiblings)
	pods := append([]*core.Pod{siblings.second}, siblings.additional...)
	for _, p := range pods {
		p.Status.ContainerStatuses = nil
	}
	now := compositionClock()
	f.config.Now = func() time.Time { return now }
	f.request.Hold.HeldSince = now.Add(10 * time.Second)
	f.pods.ExecFunc = actionableTransport(f, 1)
	w := f.config.Workflows.(*fake.Workflows).Object
	return f, func(elapsed time.Duration) {
		now = compositionClock().Add(elapsed)
		var receipts []stateport.Node
		for i, p := range pods {
			if elapsed < time.Duration(20+i*10)*time.Second {
				continue
			}
			p.Status.Phase = core.PodSucceeded
			n := w.Status.Nodes[p.Annotations["workflows.argoproj.io/node-id"]]
			n.Phase, n.FinishedAt = wf.NodeSucceeded, meta.NewTime(now)
			w.Status.Nodes[n.ID] = n
			receipts = append(receipts, stateport.Node{NodeID: n.ID, PodUID: string(p.UID), Status: stepmodel.StepPassed})
		}
		f.config.Runs.(*statefake.Runs).SeedNodes(f.request.Binding.RunID, receipts)
	}
}

func TestHeldMatrixResumesWhileSiblingsRun(t *testing.T) {
	f, advance := heldMatrix(t)
	e := newTestExecutor(t, f.config)
	advance(10 * time.Second)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	h := checkListedHold(t, rows, "")
	if !h.Actionable {
		t.Fatal("held matrix cell was not immediately resumable", h)
	}
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.writes != 1 || f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("running matrix did not permit one in-place resume", f.writes, f.dispatches, f.pods.Deletes)
	}
}

func TestHeldMatrixFirstResumable(t *testing.T) {
	f, advance := heldMatrix(t)
	e := newTestExecutor(t, f.config)
	var first time.Duration
	for _, elapsed := range []time.Duration{10 * time.Second, 20 * time.Second, 30 * time.Second, 40 * time.Second} {
		advance(elapsed)
		rows, err := e.Holds(t.Context(), f.request.Binding)
		compositionOK(t, err)
		if len(rows) != 1 || rows[0].State != "held" {
			t.Fatal("matrix lost its first held cell", rows)
		}
		if rows[0].Actionable {
			first = elapsed
			break
		}
	}
	if first != 10*time.Second {
		t.Fatal("unexpected time to first resumable hold", first)
	}
	t.Logf("fixture clock: first hold=10s; first resumable=%s from start, %s after hold", first, first-10*time.Second)
}

func TestHeldMatrixPatchCapturesRunningSources(t *testing.T) {
	f, _ := patchNative(t)
	for _, name := range []string{"other", "third", "fourth"} {
		nativeHeldSibling(t, f, name)
	}
	runs := f.config.Runs.(*statefake.Runs)
	r, err := runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	for i := range r.Admission.Plan.Entries {
		r.Admission.Plan.Entries[i].SourceScope = "main"
	}
	runs.SeedRun(r)
	w := f.config.Workflows.(*fake.Workflows).Object
	// The informer snapshot predates the siblings' native starts. Capture must
	// refresh through the API under the overlay gate, even with no source receipts.
	cached := w.DeepCopy()
	for _, name := range []string{"other", "third", "fourth"} {
		delete(cached.Status.Nodes, name)
	}
	f.config.Cache.(*fake.Cache).WorkflowObject = cached
	for _, p := range append([]*core.Pod{f.config.Pods.(heldSiblings).second}, f.config.Pods.(heldSiblings).additional...) {
		p.Status.ContainerStatuses = nil
	}
	now := compositionClock().Add(10 * time.Second)
	f.config.Now = func() time.Time { return now }
	f.request.Hold.HeldSince = now
	logs, err := runlog.Open(t.Context(), t.TempDir(), 64<<10)
	compositionOK(t, err)
	t.Cleanup(func() { compositionOK(t, logs.Close()) })
	f.config.Infrastructure = logs
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "capture" {
			// A newer receipt written during capture must not hide an older checkout.
			now = now.Add(time.Second)
			d := runlog.InfrastructureReceipt{RunID: r.ID, WorkflowUID: string(w.UID), NodeID: "other", Step: "other", PodUID: string(f.config.Pods.(heldSiblings).second.UID), Kind: "source", StartedAt: now, FinishedAt: now, Delivered: true}
			compositionOK(t, logs.RecordInfrastructure(ctx, d))
			q.Command = slices.Clone(q.Command)
			q.Command[1] = "preview"
		}
		return transport(ctx, q)
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.HoldResume(t.Context(), f.request))
	if f.writes != 1 || f.dispatches != 1 || f.pods.Deletes != 0 {
		t.Fatal("matrix did not dispatch exactly one live rerun", f.writes, f.dispatches, f.pods.Deletes)
	}
	r, err = f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	for _, path := range []string{"other", "third", "fourth"} {
		if !slices.Contains(r.Origin.PrePatchInFlight, path) {
			t.Fatal("stale informer hid an in-flight source", path, r.Origin)
		}
	}
	if f.config.Workflows.(*fake.Workflows).Gets == 0 {
		t.Fatal("capture used the stale informer")
	}
}
