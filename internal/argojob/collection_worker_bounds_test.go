package argojob

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/testwait"
	"golang.org/x/time/rate"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
)

type missingCollectionWorkflow struct {
	Workflows
	reads atomic.Int32
}

func (w *missingCollectionWorkflow) Get(_ context.Context, name string, _ meta.GetOptions) (*wf.Workflow, error) {
	w.reads.Add(1)
	return nil, apierrors.NewNotFound(schema.GroupResource{Resource: "workflows"}, name)
}

type collectionQueueBarrier struct {
	Cache
	done chan struct{}
}

func (c collectionQueueBarrier) Workflow(name string) (*wf.Workflow, bool) {
	if name == "barrier" {
		close(c.done)
	}
	return nil, false
}

type collectionRunReader interface{ Runs }
type unusedCollectionOwner struct{ collectionRunReader }

func TestCollectionWorkerRetainsEightAttemptsPerWindow(t *testing.T) {
	e, live, _, _ := reviewR2Executor(t, &reviewR2Reporter{})
	collector := e.collector
	workflows := &missingCollectionWorkflow{}
	barrier := collectionQueueBarrier{done: make(chan struct{})}
	collector.config.Workflows, collector.config.Cache, collector.config.Runs = workflows, barrier, unusedCollectionOwner{}
	// The existing wall-clock test measures 5 QPS. This test isolates the
	// per-window budget on the actual collection worker with a fixed clock.
	collector.collectionReads = rate.NewLimiter(rate.Inf, 1)
	for i := range 16 {
		b := live.binding
		b.RunID, b.Workflow.Name = fmt.Sprint("old-run-", i), fmt.Sprint("old-workflow-", i)
		collector.track(b, live.plan, trackingSeed{completed: true, archiveOnly: true})
	}
	collector.queue.Add("barrier")
	ctx, cancel := testwait.Collection(t)
	done := make(chan struct{})
	go func() { defer close(done); collector.runCollection(ctx) }()
	t.Cleanup(func() { cancel(); collector.queue.ShutDown(); <-done })
	waitForLiveWork(t, barrier.done, "collection queue did not process its first window")
	if workflows.reads.Load() != 8 {
		t.Fatal("collection worker exceeded its eight-attempt window", workflows.reads.Load())
	}
}

func TestCollectionKeepsCompleteEvidenceBeforeGiveup(t *testing.T) {
	e, live, native, now := reviewR2Executor(t, &reviewR2Reporter{})
	native.w.Status.FinishedAt = meta.NewTime(*now)
	t.Cleanup(e.collector.queue.ShutDown)
	track := &tracking{binding: live.binding, archiveOnly: true}
	if err := e.collector.startCollection(t.Context(), track); err != nil {
		t.Fatal(err)
	}
	until := track.collectionUntil
	for range 10 {
		e.collector.retryArchive(track, errArchivePending)
		*now = track.archiveRetryAt
		if !track.collectionUntil.Equal(until) {
			t.Fatal("retry extended the collection deadline")
		}
	}
	if e.config.Progress.(*reviewR2Progress).invalidated != 0 || e.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("a transient collection failure invalidated evidence")
	}
}
