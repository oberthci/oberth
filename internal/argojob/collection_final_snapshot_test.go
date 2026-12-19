package argojob_test

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/runlog"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"github.com/oberthci/oberth/internal/testwait"
	core "k8s.io/api/core/v1"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/utils/clock"
)

type expiredHandoffPods struct {
	*m8StartingUnrecordedPods
	t       *testing.T
	logs    *runlog.Store
	binding nativebinding.RunBinding
	block   bool
	closed  chan struct{}
}

func (p *expiredHandoffPods) Logs(ctx context.Context, name string, opts core.PodLogOptions) (io.ReadCloser, error) {
	if opts.Follow {
		p.t.Fatal("final collection opened a follow stream")
	}
	until, ok := ctx.Deadline()
	if !ok || until.Sub((clock.RealClock{}).Now()) > 30*time.Second {
		p.t.Fatal("final snapshot has no bounded deadline")
	}
	if p.block {
		p.Opens++
		p.closed = make(chan struct{})
		return &blockedFinalSnapshot{closed: p.closed}, nil
	}
	return p.Pods.Logs(ctx, name, opts)
}

func (p *expiredHandoffPods) Delete(ctx context.Context, name string, opts meta.DeleteOptions) error {
	ready, err := p.logs.ArchiveReady(ctx, p.binding.RunID, p.binding.Workflow.UID)
	if err != nil || !ready {
		p.t.Fatal("source deletion preceded updated archive handoff", ready, err)
	}
	entries, err := p.logs.Containers(ctx, p.binding.RunID)
	if err != nil || len(entries) != 2 {
		p.t.Fatal("source deletion preceded both receipts", entries, err)
	}
	for _, entry := range entries {
		if entry.State != runlog.Captured || entry.Reason != "" {
			p.t.Fatal("source deletion preceded captured output", entry)
		}
	}
	return p.Pods.Delete(ctx, name, opts)
}

type blockedFinalSnapshot struct{ closed chan struct{} }

func (s *blockedFinalSnapshot) Read([]byte) (int, error) {
	<-s.closed
	return 0, errors.New("snapshot closed")
}
func (s *blockedFinalSnapshot) Close() error { close(s.closed); return nil }

func TestExpiredHandoffFinalCaptureAndRelease(t *testing.T) {
	t.Parallel()
	window := testwait.CollectionWindow(t)
	for _, mode := range []string{"captured", "blocked", "missing-identity", "missing-logs"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			// Virtual time paces the reads and expires the blocked snapshot, so the
			// window follows the test deadline whatever the load.
			synctest.Test(t, func(t *testing.T) { expiredHandoffFinalCapture(t, mode, window) })
		})
	}
}

func expiredHandoffFinalCapture(t *testing.T, mode string, window time.Duration) {
	db, native, b, pod := collectionFixture(t)
	native.Object.DeletionTimestamp = nil
	native.Object.Status.Nodes = wf.Nodes{}
	native.Object.Finalizers = append(native.Object.Finalizers, "another.ci/owner")
	pod.Spec.Containers = []core.Container{{Name: "main"}, {Name: "wait"}}
	pod.ResourceVersion = "2"
	pod.Status.Phase = core.PodRunning
	pod.Status.ContainerStatuses[1].State = core.ContainerState{Running: &core.ContainerStateRunning{}}
	if mode == "missing-identity" {
		delete(pod.Annotations, "workflows.argoproj.io/node-name")
	}
	sequence, err := db.BeginEvidence(t.Context(), stateport.Action{}, stateport.EvidenceStart{RunID: b.RunID, Nodes: 1})
	compositionOK(t, err)
	compositionOK(t, db.PutNodes(t.Context(), stateport.Action{}, stateport.NodeBatch{RunID: b.RunID, Sequence: sequence, Nodes: []stateport.Node{{NodeID: "old-node", Path: "build", Template: "build", PodName: "old-pod", Attempt: 1, Status: stepmodel.StepPassed, Exit: new(0), Credential: new(false)}}}))
	compositionOK(t, db.CompleteEvidence(t.Context(), stateport.Action{}, stateport.EvidenceCompletion{RunID: b.RunID, Sequence: sequence}))
	r, err := db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	compositionOK(t, db.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	logs, err := runlog.Open(t.Context(), t.TempDir(), 4096)
	compositionOK(t, err)
	logs.BindArchiveOwner(db)
	defer func() { compositionOK(t, logs.Close()) }()
	pods := &expiredHandoffPods{m8StartingUnrecordedPods: &m8StartingUnrecordedPods{Pods: &fake.Pods{Object: pod}}, t: t, logs: logs, binding: b, block: mode == "blocked"}
	metrics := &argojob.Metrics{}
	config := argojob.Config{ObservationTimeout: window, Metrics: metrics, Runs: db, Progress: db, Logs: logs, Workflows: native, Pods: pods, Cache: &fake.Cache{WorkflowObject: native.Object}, Now: compositionClock}
	if mode == "missing-logs" {
		config.Logs, config.Archives = nil, logs
	}
	e := newTestExecutor(t, config)
	_, _, _ = argojob.ReviewExpiredArchivePasses(e, t.Context(), b)
	if slices.Contains(native.Object.Finalizers, nativebinding.RecordFinalizer) || !slices.Contains(native.Object.Finalizers, "another.ci/owner") {
		t.Fatal("final attempt did not release only the record finalizer", native.Object.Finalizers)
	}
	archive, err := db.ArchiveState(t.Context(), b.RunID)
	compositionOK(t, err)
	r, err = db.Run(t.Context(), b.RunID)
	compositionOK(t, err)
	if mode == "captured" {
		pods.assertCaptured(archive.Handoff != nil, r.EvidenceComplete, metrics.IncompleteEvidence.Load())
	} else {
		pods.assertFailed(native.Object, archive.Handoff != nil, r.EvidenceComplete, metrics.IncompleteEvidence.Load())
	}
}

func (p *expiredHandoffPods) assertCaptured(ready, evidenceComplete bool, incomplete uint64) {
	p.t.Helper()
	if p.Object != nil || p.Deletes != 1 || !ready || !evidenceComplete || incomplete != 0 {
		p.t.Fatal("final snapshot did not complete proof and cleanup", p.Deletes, ready, evidenceComplete)
	}
}

func (p *expiredHandoffPods) assertFailed(w *wf.Workflow, ready, evidenceComplete bool, incomplete uint64) {
	p.t.Helper()
	if p.Object == nil || p.Deletes != 0 || w.Annotations["oberth.ci/evidence-incomplete"] == "" || incomplete != 1 {
		p.t.Fatal("failed final attempt deleted a source or retained the guard", p.Deletes, w.Annotations)
	}
	if !p.block {
		if p.Opens != 0 || !ready || !evidenceComplete {
			p.t.Fatal("refused identity invalidated committed evidence", p.Opens, ready, evidenceComplete)
		}
		return
	}
	p.assertInterrupted(ready, evidenceComplete)
}

func (p *expiredHandoffPods) assertInterrupted(ready, evidenceComplete bool) {
	p.t.Helper()
	if p.Opens != 1 || p.closed == nil || ready || evidenceComplete {
		p.t.Fatal("blocked final snapshot was skipped or retained stale proof", p.Opens, ready, evidenceComplete)
	}
	select {
	case <-p.closed:
	default:
		p.t.Fatal("expired snapshot reader was not closed")
	}
}
