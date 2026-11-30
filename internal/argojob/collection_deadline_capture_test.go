package argojob

import (
	"context"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/runlog"
)

type captureAtCleanup struct {
	Workflows
	executor *Executor
	tracking *tracking
	done     chan struct{}
	respond  func()
}

func (w captureAtCleanup) Patch(ctx context.Context, request PatchRequest) (*wf.Workflow, error) {
	go func() {
		defer close(w.done)
		w.executor.captured(captureJob{binding: w.tracking.binding, origin: w.tracking}, []runlog.ContainerLog{{PodUID: "pod", Container: "main"}})
	}()
	w.respond()
	return nil, nil // Successful native response; avoid fake-client locks joining the workers.
}
func TestCollectionExpiryOverlapsCaptureFailure(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	tr.capturing = 1
	done := make(chan struct{})
	f.executor.config.Workflows = captureAtCleanup{f.executor.config.Workflows, f.executor, tr, done, func() { <-time.After(10 * time.Millisecond) }}
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	<-done
}

func TestCollectionExpiryCaptureFailureCannotDelayRelease(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	tr.capturing = 1
	f.clock.SetTime(tr.collectionUntil)
	f.executor.captured(captureJob{binding: tr.binding, origin: tr}, []runlog.ContainerLog{{PodUID: "pod", Container: "main"}})
	f.executor.process(t.Context(), f.name)
	assertCollectionGivenUp(t, f, "store-begin-refusal")
}

func TestCollectionExpiryCaptureFailurePreservesCleanupBackoff(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	native := &deadlineNativeFailure{Workflows: f.executor.config.Workflows, fail: true, operation: "patch"}
	f.executor.config.Workflows = native
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	until := tr.archiveRetryAt
	tr.capturing = 1
	f.executor.captured(captureJob{binding: tr.binding, origin: tr}, []runlog.ContainerLog{{PodUID: "pod", Container: "main"}})
	if !tr.archiveRetryAt.Equal(until) {
		t.Fatal("capture failure moved native cleanup backoff")
	}
	native.fail = false
	f.clock.SetTime(until)
	f.executor.process(t.Context(), f.name)
	assertCollectionGivenUp(t, f, "store-begin-refusal")
}
