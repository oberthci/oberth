package argojob

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

// The native debug-retention bound covers the whole collection, not a separate
// evidence window followed by indefinite log-archive retries.
const collectionTimeout = time.Duration(workflowRetentionSeconds) * time.Second
const collectionIncompleteAnnotation = "oberth.ci/evidence-incomplete"
const collectionDeadlineAnnotation = "oberth.ci/collection-deadline"

var errCollectionStore = errors.New("native evidence store is unavailable")
var errFinalCollectionCapture = errors.New("final collection capture failed")

// A fallback deadline belongs to the native source, so missing run storage and
// reconstruction of tracking cannot grant another collection window.
func (e *Executor) startCollection(parent context.Context, t *tracking) error {
	e.mu.Lock()
	started := !t.collectionUntil.IsZero()
	e.mu.Unlock()
	if started {
		return nil
	}
	var until time.Time
	if e.config.Cache != nil {
		if w, ok := e.config.Cache.Workflow(t.binding.Workflow.Name); ok && string(w.UID) == t.binding.Workflow.UID {
			until = collectionDeadline(w, t.historical)
		}
	}
	if until.IsZero() {
		ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
		defer cancel()
		if err := e.collectionRead(ctx); err != nil {
			return err
		}
		_, err := e.updateCollection(ctx, t.binding, func(w *wf.Workflow) bool {
			until = collectionDeadline(w, t.historical)
			if !until.IsZero() {
				return false
			}
			until = e.config.Now().Add(collectionTimeout)
			w.Annotations[collectionDeadlineAnnotation] = until.UTC().Format(time.RFC3339Nano)
			return true
		})
		if err != nil {
			return err
		}
	}
	absent := until.IsZero()
	if absent {
		until = e.config.Now().Add(collectionTimeout)
	}
	e.mu.Lock()
	t.collectionUntil = until
	e.mu.Unlock()
	e.queue.AddAfter(t.binding.Workflow.Name, until.Sub(e.config.Now()))
	if absent {
		return errArchivePending
	}
	return nil
}

func collectionDeadline(w *wf.Workflow, historical bool) time.Time {
	if until, err := time.Parse(time.RFC3339Nano, w.Annotations[collectionDeadlineAnnotation]); err == nil {
		return until
	}
	if !historical && !w.Status.FinishedAt.IsZero() {
		return w.Status.FinishedAt.Add(collectionTimeout)
	}
	return time.Time{}
}

func (e *Executor) collectionExpired(t *tracking) bool {
	return !t.collectionUntil.IsZero() && !e.config.Now().Before(t.collectionUntil)
}

func (e *Executor) settleExpiredCollection(parent context.Context, t *tracking) bool {
	if !t.archiveOnly || !e.collectionExpired(t) {
		return false
	}
	// Expiry also retires historical and incomplete collections. Keep the
	// recovery fence and retry tracking until their private bytes are removed.
	if err := e.dropPatch(t.binding.RunID); err != nil {
		e.retryRelease(t, err)
		return true
	}
	ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
	ready, readyErr := e.archiveReady(ctx, t)
	cancel()
	if parent.Err() != nil {
		return true
	}
	var err error
	if ready {
		ctx, cancel = context.WithTimeout(parent, e.config.ObservationTimeout)
		err = e.observeArchiveSource(ctx, t, true)
		cancel()
		if errors.Is(err, errFinalCollectionCapture) || errors.Is(err, errArchivePending) {
			e.mu.Lock()
			t.lastError = err.Error()
			e.mu.Unlock()
			// A failed final snapshot must not retain the guard forever. Recheck
			// the handoff: a new reservation may have invalidated its generation.
			ctx, cancel = context.WithTimeout(parent, e.config.ObservationTimeout)
			ready, readyErr = e.archiveReady(ctx, t)
			cancel()
			if ready {
				readyErr = err // Committed evidence must survive native release.
			}
			err = e.abandonCollection(parent, t, readyErr)
		}
	} else {
		err = e.abandonCollection(parent, t, readyErr)
	}
	if parent.Err() == nil {
		if err != nil {
			e.retryRelease(t, err)
		} else {
			e.queue.Forget(t.binding.Workflow.Name)
			e.retire(t)
		}
	}
	return true
}

func (e *Executor) abandonCollection(parent context.Context, t *tracking, readyErr error) error {
	if t.historical {
		t.settled = true
		return nil
	}
	markErr := readyErr
	// An unreadable handoff cannot authorize invalidating committed evidence.
	if !t.collectionAbandoned && readyErr == nil {
		ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
		markErr = errCollectionStore
		if e.config.Progress != nil {
			markErr = e.config.Progress.AdvanceNative(ctx, t.binding.RunID)
		}
		cancel()
		if parent.Err() != nil {
			return parent.Err()
		}
		t.collectionAbandoned = true
	}
	// A blocked store cannot consume the native finalizer-release budget.
	ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
	changed, releaseErr := e.releaseIncomplete(ctx, t.binding)
	cancel()
	t.collectionReportPending = t.collectionReportPending || changed
	if releaseErr != nil {
		return errors.Join(markErr, releaseErr)
	}
	if t.collectionReportPending {
		e.mu.Lock()
		lastError := t.lastError
		e.mu.Unlock()
		e.config.Metrics.IncompleteEvidence.Add(1)
		e.config.Logger.ErrorContext(parent, reasonCollectionIncomplete, "run_id", t.binding.RunID, "cause", errors.Join(errors.New("collection deadline exceeded: "+lastError), markErr))
		t.collectionReportPending = false
	}
	t.settled = true
	return nil
}

// Give-up is a metadata-only mutation: it can drain a terminating namespace
// without a run record, a working store, new retention policy or another owner.
func (e *Executor) releaseIncomplete(ctx context.Context, b nativebinding.RunBinding) (bool, error) {
	return e.updateCollection(ctx, b, func(w *wf.Workflow) bool {
		if w.Annotations[collectionIncompleteAnnotation] != "" && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
			return false
		}
		w.Annotations[collectionIncompleteAnnotation] = reasonCollectionIncomplete
		w.Finalizers = slices.DeleteFunc(w.Finalizers, func(f string) bool { return f == nativebinding.RecordFinalizer })
		return true
	})
}

func (e *Executor) updateCollection(ctx context.Context, b nativebinding.RunBinding, update func(*wf.Workflow) bool) (bool, error) {
	changed := false
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := ctx.Err(); err != nil {
			return err
		}
		w, err := e.config.Workflows.Get(ctx, b.Workflow.Name, meta.GetOptions{})
		if apierrors.IsNotFound(err) {
			changed = true // Confirmed absence also settles an incomplete collection.
			return nil
		}
		if err != nil {
			return err
		}
		if string(w.UID) != b.Workflow.UID || w.Namespace != b.Workflow.Namespace || w.Labels[nativebinding.EngineLabel] != nativebinding.EngineValue || w.Labels[nativebinding.RunLabel] != b.RunID {
			return ownership(nil)
		}
		w = w.DeepCopy()
		if w.Annotations == nil {
			w.Annotations = map[string]string{}
		}
		changed = update(w)
		if !changed {
			return nil
		}
		body, err := json.Marshal([]map[string]any{
			{"op": "test", "path": "/metadata/uid", "value": b.Workflow.UID},
			{"op": "replace", "path": "/metadata/resourceVersion", "value": w.ResourceVersion},
			{"op": "add", "path": "/metadata/annotations", "value": w.Annotations},
			{"op": "add", "path": "/metadata/finalizers", "value": w.Finalizers},
		})
		if err != nil {
			return err
		}
		_, err = e.config.Workflows.Patch(ctx, PatchRequest{Name: w.Name, Body: body})
		return err
	})
	return changed, err
}
