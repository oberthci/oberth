package argojob

import (
	"slices"
	"strings"
	"testing"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Only Workflow discovery lags; Pod reads and native mutations remain real.
type collectionReplayCache struct {
	Cache
	workflow *wf.Workflow
}

func (c collectionReplayCache) Workflow(string) (*wf.Workflow, bool) {
	return c.workflow.DeepCopy(), true
}

func TestCollectionCleanupDeletedSourceReplayReportsOnce(t *testing.T) {
	for _, loseReply := range []bool{false, true} {
		mode := "acknowledged"
		if loseReply {
			mode = "lost_reply"
		}
		t.Run(mode, func(t *testing.T) {
			for _, source := range []string{"source_deleted_stale", "source_present_stale", "source_deleted_fresh"} {
				t.Run(source, func(t *testing.T) { collectionCleanupReplay(t, loseReply, source) })
			}
		})
	}
}

func collectionCleanupReplay(t *testing.T, loseReply bool, source string) {
	t.Helper()
	f := newDeadlineTrial(t, "store-begin-refusal")
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	stale := collectionReplaySnapshot(t, f)
	native := &lostCleanupReply{Workflows: f.executor.config.Workflows, loseReply: loseReply}
	f.executor.config.Workflows = native
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	if loseReply {
		if native.lost != 1 {
			t.Fatal("fixture did not lose the committed cleanup reply")
		}
		confirmLostCleanupReply(t, f, tr)
	}
	assertCollectionGivenUp(t, f, "store-begin-refusal")
	if source != "source_present_stale" {
		deleteReleasedCollection(t, f)
	}
	if source != "source_deleted_fresh" {
		f.executor.config.Cache = collectionReplayCache{Cache: f.executor.config.Cache, workflow: stale}
	}
	// Step the worker's discovery/reconciliation path after the original tracker
	// has retired. No process restart or new source identity is involved.
	for range 3 {
		if f.executor.resumeCollection(t.Context(), f.name) {
			f.executor.process(t.Context(), f.name)
		}
		f.clock.Step(collectionTimeout)
		errors := strings.Count(f.output.String(), `"level":"ERROR"`)
		metrics := f.executor.config.Metrics.IncompleteEvidence.Load()
		if errors != 1 || metrics != 1 {
			t.Fatalf("confirmed cleanup replay emitted %d ERRORs and %d incomplete metrics; want one each", errors, metrics)
		}
	}
	if f.executor.tracked[f.name] != nil {
		t.Fatal("settled source replay retained tracking")
	}
}

func collectionReplaySnapshot(t *testing.T, f deadlineTrial) *wf.Workflow {
	t.Helper()
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || w.Annotations[collectionIncompleteAnnotation] != "" {
		t.Fatal("replay fixture is not an unsettled held source")
	}
	return w
}

func deleteReleasedCollection(t *testing.T, f deadlineTrial) {
	t.Helper()
	w, err := f.client.Get(t.Context(), f.name, meta.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || !slices.Contains(w.Finalizers, "another.ci/owner") || w.Annotations[collectionIncompleteAnnotation] != reasonCollectionIncomplete {
		t.Fatal("fixture did not commit the native cleanup")
	}
	// Release the other owner's finalizer before native deletion. The fake
	// client itself does not enforce Kubernetes' finalizer gate.
	w.Finalizers = nil
	if _, err := f.client.Update(t.Context(), w, meta.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := f.client.Delete(t.Context(), f.name, meta.DeleteOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Get(t.Context(), f.name, meta.GetOptions{}); !apierrors.IsNotFound(err) {
		t.Fatal("fixture did not delete the native source", err)
	}
}

func TestCollectionDiscoveryReadFailureRetainsRecovery(t *testing.T) {
	for _, source := range []string{"held", "released", "deleted", "replaced"} {
		t.Run(source, func(t *testing.T) {
			f := newDeadlineTrial(t, "store-begin-refusal")
			stale := collectionReplaySnapshot(t, f)
			prepareCollectionDiscoverySource(t, f, source, stale)
			f.executor.config.Cache = collectionReplayCache{Cache: f.executor.config.Cache, workflow: stale}
			native := &deadlineNativeFailure{Workflows: f.executor.config.Workflows, fail: true, operation: "get"}
			f.executor.config.Workflows = native
			marks, metrics, output := f.records.marks, f.executor.config.Metrics.IncompleteEvidence.Load(), f.output.String()
			if !f.executor.resumeCollection(t.Context(), f.name) || f.executor.tracked[f.name] != nil || f.executor.queue.NumRequeues(f.name) != 1 {
				t.Fatal("failed discovery read did not retain untracked queue recovery")
			}
			if f.records.marks != marks || f.executor.config.Metrics.IncompleteEvidence.Load() != metrics || f.output.String() != output {
				t.Fatal("failed discovery read changed evidence or reported an outcome")
			}
			native.fail = false
			resumed := f.executor.resumeCollection(t.Context(), f.name)
			if resumed != (source == "held") || (f.executor.tracked[f.name] != nil) != resumed {
				t.Fatal("discovery did not follow authoritative source state after recovery")
			}
		})
	}
}

func prepareCollectionDiscoverySource(t *testing.T, f deadlineTrial, source string, stale *wf.Workflow) {
	t.Helper()
	if source == "held" {
		return
	}
	tr := primeCollectionDeadline(t, f, "store-begin-refusal")
	f.clock.SetTime(tr.collectionUntil)
	f.executor.process(t.Context(), f.name)
	assertCollectionGivenUp(t, f, "store-begin-refusal")
	if source != "released" {
		deleteReleasedCollection(t, f)
	}
	if source == "replaced" {
		replacement := stale.DeepCopy()
		replacement.UID = "replacement-uid"
		replacement.ResourceVersion = ""
		if _, err := f.client.Create(t.Context(), replacement, meta.CreateOptions{}); err != nil {
			t.Fatal(err)
		}
	}
}
