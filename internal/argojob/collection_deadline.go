package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/nativebinding"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

// The native debug-retention bound covers the whole collection, not a separate
// evidence window followed by indefinite log-archive retries.
const collectionTimeout = time.Duration(workflowRetentionSeconds) * time.Second
const collectionIncompleteAnnotation = "oberth.ci/evidence-incomplete"

var errCollectionStore = errors.New("native evidence store is unavailable")

func (e *Executor) startCollection(t *tracking) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.startCollectionLocked(t)
}

func (e *Executor) startCollectionLocked(t *tracking) {
	if !t.collectionUntil.IsZero() {
		return
	}
	started := e.config.Now()
	if !t.historical && e.config.Cache != nil {
		if w, ok := e.config.Cache.Workflow(t.binding.Workflow.Name); ok && string(w.UID) == t.binding.Workflow.UID && !w.Status.FinishedAt.IsZero() {
			started = w.Status.FinishedAt.Time
		}
	}
	t.collectionUntil = started.Add(collectionTimeout)
	e.queue.AddAfter(t.binding.Workflow.Name, t.collectionUntil.Sub(e.config.Now()))
}

func (e *Executor) collectionExpired(t *tracking) bool {
	return !t.collectionUntil.IsZero() && !e.config.Now().Before(t.collectionUntil)
}

func (e *Executor) settleExpiredCollection(ctx context.Context, t *tracking) bool {
	if !t.archiveOnly || !e.collectionExpired(t) {
		return false
	}
	e.abandonCollection(ctx, t)
	if ctx.Err() == nil {
		e.queue.Forget(t.binding.Workflow.Name)
		e.retire(t)
	}
	return true
}

func (e *Executor) abandonCollection(parent context.Context, t *tracking) {
	if t.historical {
		t.settled = true
		return
	}
	ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
	markErr := errCollectionStore
	if e.config.Progress != nil {
		markErr = e.config.Progress.AdvanceNative(ctx, t.binding.RunID)
	}
	cancel()
	if parent.Err() != nil {
		return
	}
	// A blocked store cannot consume the native finalizer-release budget.
	ctx, cancel = context.WithTimeout(parent, e.config.ObservationTimeout)
	changed, releaseErr := e.releaseIncomplete(ctx, t.binding)
	cancel()
	if changed || releaseErr != nil {
		e.config.Metrics.IncompleteEvidence.Add(1)
		e.config.Logger.ErrorContext(parent, reasonCollectionIncomplete, "run_id", t.binding.RunID, "cause", errors.Join(errors.New("collection deadline exceeded: "+t.lastError), markErr, releaseErr))
	}
	t.settled = true
}

// Give-up is a metadata-only mutation: it can drain a terminating namespace
// without a run record, a working store, new retention policy or another owner.
func (e *Executor) releaseIncomplete(ctx context.Context, b nativebinding.RunBinding) (bool, error) {
	changed := true
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		w, err := e.config.Workflows.Get(ctx, b.Workflow.Name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if string(w.UID) != b.Workflow.UID || w.Namespace != b.Workflow.Namespace || w.Labels[nativebinding.EngineLabel] != nativebinding.EngineValue || w.Labels[nativebinding.RunLabel] != b.RunID {
			return ownership(nil)
		}
		if w.Annotations[collectionIncompleteAnnotation] != "" && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
			changed = false
			return nil
		}
		annotations := maps.Clone(w.Annotations)
		if annotations == nil {
			annotations = map[string]string{}
		}
		annotations[collectionIncompleteAnnotation] = reasonCollectionIncomplete
		finalizers := slices.DeleteFunc(slices.Clone(w.Finalizers), func(f string) bool { return f == nativebinding.RecordFinalizer })
		body, err := json.Marshal([]map[string]any{
			{"op": "test", "path": "/metadata/uid", "value": b.Workflow.UID},
			{"op": "replace", "path": "/metadata/resourceVersion", "value": w.ResourceVersion},
			{"op": "add", "path": "/metadata/annotations", "value": annotations},
			{"op": "add", "path": "/metadata/finalizers", "value": finalizers},
		})
		if err != nil {
			return err
		}
		_, err = e.config.Workflows.Patch(ctx, PatchRequest{Name: w.Name, Body: body})
		return err
	})
	return changed, err
}
