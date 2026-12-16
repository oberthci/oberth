package argojob

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type deadlineNativeFailure struct {
	Workflows
	fail      bool
	operation string
	calls     int
}

func (w *deadlineNativeFailure) Get(ctx context.Context, name string, options meta.GetOptions) (*wf.Workflow, error) {
	w.calls++
	if w.fail && w.operation == "get" {
		return nil, errors.New("temporary native API failure")
	}
	return w.Workflows.Get(ctx, name, options)
}

func (w *deadlineNativeFailure) Patch(ctx context.Context, request PatchRequest) (*wf.Workflow, error) {
	w.calls++
	if w.fail && w.operation == "patch" {
		return nil, errors.New("temporary native API failure")
	}
	return w.Workflows.Patch(ctx, request)
}

func TestCollectionDeadlineCleanupFailureKeepsRecovery(t *testing.T) {
	for _, operation := range []string{"get", "patch"} {
		t.Run(operation, func(t *testing.T) { collectionCleanupRecovery(t, operation) })
	}
}

func collectionCleanupRecovery(t *testing.T, operation string) {
	t.Helper()
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	native := &deadlineNativeFailure{Workflows: f.executor.config.Workflows, fail: true, operation: operation}
	f.executor.config.Workflows = native
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	assertCollectionCleanupPending(t, f, tr)
	calls, begins := native.calls, f.records.begins
	// Recovery needs no new watch event. Replays cannot bypass the same backoff.
	if !tr.archiveRetryAt.After(f.clock.Now()) || tr.archiveRetryAt.Sub(f.clock.Now()) > archiveRetryMax {
		t.Fatal("native cleanup did not retain the existing collector backoff")
	}
	for range 20 {
		f.executor.resumeCollection(t.Context(), f.name)
		f.executor.process(t.Context(), f.name)
	}
	if native.calls != calls {
		t.Fatal("replay bypassed the cleanup backoff")
	}
	// A second failed transport attempt must retain ownership and not repeat
	// the evidence invalidation or reopen evidence collection.
	f.clock.SetTime(tr.archiveRetryAt)
	f.executor.process(t.Context(), f.name)
	if f.executor.tracked[f.name] != tr || tr.settled || f.records.marks != 1 || f.records.begins != begins {
		t.Fatal("cleanup transport repeated or abandoned collection work")
	}
	native.fail = false
	f.clock.SetTime(tr.archiveRetryAt)
	f.executor.process(t.Context(), f.name)
	assertCollectionGivenUp(t, f, "store-begin-refusal")
	assertCollectionStaysSettled(t, f)
}

func assertCollectionCleanupPending(t *testing.T, f deadlineTrial, tr *tracking) {
	t.Helper()
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil || !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
		t.Fatal("bad failure injection", err)
	}
	if f.executor.tracked[f.name] != tr || tr.settled {
		t.Fatal("transient cleanup failure retired tracking while the record finalizer is still held")
	}
	if strings.Contains(f.output.String(), `"level":"ERROR"`) || f.executor.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("unsuccessful native cleanup reported a settled give-up")
	}
}

func TestCollectionDeadlineWithoutFinishSurvivesRestart(t *testing.T) {
	for _, failure := range []string{"store-begin-refusal", "missing-run-record", "missing-store-config"} {
		for _, finish := range []string{"missing", "late"} {
			t.Run(failure+"/"+finish, func(t *testing.T) { collectionWithoutFinishRestart(t, failure, finish) })
		}
	}
}

func collectionWithoutFinishRestart(t *testing.T, failure, finish string) {
	t.Helper()
	f := newDeadlineTrial(t, failure)
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.Status.FinishedAt = meta.Time{}
	if _, err = f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if !f.executor.resumeCollection(t.Context(), f.name) {
		t.Fatal("not restored")
	}
	first := f.executor.tracked[f.name]
	if err := f.executor.startCollection(t.Context(), first); err != nil {
		t.Fatal(err)
	}
	f.clock.Step(collectionTimeout / 2)
	if finish == "late" {
		finishCollectionLater(t, f)
	}
	restarted := newTestExecutor(t, f.executor.config)
	t.Cleanup(restarted.queue.ShutDown)
	t.Cleanup(restarted.collector.queue.ShutDown)
	if !restarted.collector.resumeCollection(t.Context(), f.name) {
		t.Fatal("restart did not restore")
	}
	second := restarted.collector.tracked[f.name]
	if err := restarted.collector.startCollection(t.Context(), second); err != nil {
		t.Fatal(err)
	}
	if !second.collectionUntil.Equal(first.collectionUntil) {
		t.Errorf("restart extended missing-Finish deadline by %v", second.collectionUntil.Sub(first.collectionUntil))
	}
	f.clock.SetTime(first.collectionUntil)
	restarted.collector.process(t.Context(), f.name)
	w, err = f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil || slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
		t.Error("original collection deadline passed with the finalizer still held")
	}
}

func finishCollectionLater(t *testing.T, f deadlineTrial) {
	t.Helper()
	// A later native Finish must not replace the first-attempt fallback.
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.Status.FinishedAt = meta.NewTime(f.clock.Now())
	if _, err = f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionDeadlineHistoricalReplayDoesNotReopenWindow(t *testing.T) {
	f := newDeadlineTrial(t, "missing-store-config")
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.Finalizers = []string{"another.ci/owner"}
	w.Status.FinishedAt = meta.NewTime(f.clock.Now().Add(-2 * collectionTimeout))
	if _, err = f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if !f.executor.resumeCollection(t.Context(), f.name) {
		t.Fatal("not restored")
	}
	tr := f.executor.tracked[f.name]
	if err := f.executor.startCollection(t.Context(), tr); err != nil {
		t.Fatal(err)
	}
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	if f.executor.tracked[f.name] != nil {
		t.Fatal("not retired")
	}
	f.clock.Step(time.Second)
	restarted := newTestExecutor(t, f.executor.config)
	t.Cleanup(restarted.queue.ShutDown)
	t.Cleanup(restarted.collector.queue.ShutDown)
	f.executor = restarted.collector
	if f.executor.resumeCollection(t.Context(), f.name) {
		again := f.executor.tracked[f.name]
		if err := f.executor.startCollection(t.Context(), again); err != nil {
			t.Fatal(err)
		}
		t.Fatalf("expired history reopened a %v collection window", again.collectionUntil.Sub(f.clock.Now()))
	}
}

type unreadableDeadlineHandoff struct{ ArchiveStore }

func (unreadableDeadlineHandoff) ArchiveReady(context.Context, string, string) (bool, error) {
	return false, errors.New("archive handoff is unavailable")
}

func TestCollectionDeadlinePreservesUnreadableHandoff(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	f.records.complete[f.records.row.ID] = true
	f.executor.config.Archives = unreadableDeadlineHandoff{}
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	assertCollectionReleased(t, f, "store-begin-refusal")
	assertCollectionVisibility(t, f)
	if f.records.marks != 0 || !f.records.complete[f.records.row.ID] {
		t.Fatal("unreadable handoff authorized evidence invalidation")
	}
}

func TestExpiredHandoffFailedHistoricalSnapshotKeepsRunFacts(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	w.Finalizers, w.Spec.TTLStrategy = []string{"another.ci/owner"}, nil
	if _, err := f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	tr.historical = true
	f.records.complete[tr.binding.RunID], f.records.archives[tr.binding.RunID] = true, true
	f.executor.config.Pods = nil // The final source inventory cannot complete.
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	w, err = f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if f.executor.tracked[f.name] != nil || f.records.marks != 0 || !f.records.complete[tr.binding.RunID] || w.Annotations[collectionIncompleteAnnotation] != "" || f.executor.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("expired historical snapshot reopened collection or rewrote run facts")
	}
}
