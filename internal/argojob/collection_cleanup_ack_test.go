package argojob

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

type lostCleanupReply struct {
	Workflows
	loseReply bool
	lost      int
}

func (w *lostCleanupReply) Patch(ctx context.Context, request PatchRequest) (*wf.Workflow, error) {
	updated, err := w.Workflows.Patch(ctx, request)
	if err == nil && w.loseReply && w.lost == 0 {
		w.lost++
		return nil, errors.New("cleanup PATCH committed but its response was lost")
	}
	return updated, err
}

func TestCollectionCleanupLostReplyStillReportsOutcome(t *testing.T) {
	for _, loseReply := range []bool{false, true} {
		name := "acknowledged_control"
		if loseReply {
			name = "committed_reply_lost"
		}
		t.Run(name, func(t *testing.T) { collectionCleanupLostReply(t, loseReply) })
	}
}

func collectionCleanupLostReply(t *testing.T, loseReply bool) {
	t.Helper()
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	native := &lostCleanupReply{Workflows: f.executor.config.Workflows, loseReply: loseReply}
	f.executor.config.Workflows = native
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil || slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || w.Annotations[collectionIncompleteAnnotation] != reasonCollectionIncomplete {
		t.Fatal("fixture did not apply native cleanup", w, err)
	}
	if loseReply {
		if native.lost != 1 {
			t.Fatal("fixture did not lose the committed cleanup reply")
		}
		confirmLostCleanupReply(t, f, tr)
	}
	if f.executor.tracked[f.name] != nil || f.records.marks != 1 {
		t.Fatal("confirmed cleanup failed to retire or repeated evidence invalidation")
	}
	errorCount := strings.Count(f.output.String(), `"level":"ERROR"`)
	metrics := f.executor.config.Metrics.IncompleteEvidence.Load()
	if errorCount != 1 || metrics != 1 {
		t.Errorf("confirmed give-up after cleanup emitted %d ERRORs and %d incomplete metrics; want one each", errorCount, metrics)
	}
	assertCollectionStaysSettled(t, f)
}

func TestCollectionCleanupReadFailureDoesNotRepeatReportedOutcome(t *testing.T) {
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	// A queued tracker can outlive another confirmed cleanup of the same source.
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if w.Annotations == nil {
		w.Annotations = make(map[string]string)
	}
	w.Annotations[collectionIncompleteAnnotation] = reasonCollectionIncomplete
	w.Finalizers = slices.DeleteFunc(w.Finalizers, func(f string) bool { return f == nativebinding.RecordFinalizer })
	if _, err := f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	native := &deadlineNativeFailure{Workflows: f.executor.config.Workflows, fail: true, operation: "get"}
	f.executor.config.Workflows = native
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	if f.executor.tracked[f.name] != tr || !tr.archiveRetryAt.After(f.clock.Now()) {
		t.Fatal("read failure did not retain cleanup recovery")
	}
	native.fail = false
	f.clock.SetTime(tr.archiveRetryAt)
	f.executor.process(t.Context(), f.name)
	if f.executor.tracked[f.name] != nil || f.records.marks != 1 {
		t.Fatal("confirmed cleanup failed to retire or repeated evidence invalidation")
	}
	if strings.Contains(f.output.String(), `"level":"ERROR"`) || f.executor.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("read failure repeated an already recorded give-up")
	}
}

func confirmLostCleanupReply(t *testing.T, f deadlineTrial, tr *tracking) {
	t.Helper()
	if retained := f.executor.tracked[f.name]; retained != tr || !tr.archiveRetryAt.After(f.clock.Now()) {
		t.Fatal("lost reply was not reconciled through the existing backoff")
	}
	if strings.Contains(f.output.String(), `"level":"ERROR"`) || f.executor.config.Metrics.IncompleteEvidence.Load() != 0 {
		t.Fatal("unconfirmed release reported a terminal outcome")
	}
	f.clock.SetTime(tr.archiveRetryAt)
	f.executor.process(t.Context(), f.name)
}
