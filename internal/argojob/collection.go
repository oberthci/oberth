package argojob

import (
	"context"
	"encoding/json"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
)

const workflowRetentionSeconds int32 = 86400
const collectionHoldLabel = "oberth.ci/archive-held"

// Watch replay resumes collection after a crash between Finish and the patch.
func (e *Executor) resumeCollection(ctx context.Context, name string) bool {
	e.mu.Lock()
	active := e.tracked[name] != nil
	e.mu.Unlock()
	if active {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	w, err := e.collectionSource(ctx, name)
	if err != nil {
		e.queue.AddRateLimited(name)
		return true
	}
	if w == nil {
		return false
	}
	var r stateport.Run
	err = errCollectionStore
	if e.config.Runs != nil {
		r, err = e.config.Runs.Run(ctx, w.Labels[nativebinding.RunLabel])
	}
	if err == nil && !terminalChild(r) {
		return false
	}
	if err == nil && e.recoverResumeAvailability(ctx, r, w) {
		return true
	}
	if err == nil {
		err = e.restoreCollection(ctx, r, w)
	}
	if err != nil {
		b := nativebinding.RunBinding{RunID: w.Labels[nativebinding.RunLabel], Workflow: nativebinding.Object{Namespace: w.Namespace, Name: w.Name, UID: string(w.UID)}}
		e.track(b, admissioncontract.Plan{}, trackingSeed{completed: true, archiveOnly: true, historical: w.Spec.TTLStrategy == nil && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer)})
	}
	e.queue.Forget(name)
	return true
}

// Discovery can lag both the give-up marker and deletion. Only a current
// native source can authorize starting another collection.
func (e *Executor) collectionSource(ctx context.Context, name string) (*wf.Workflow, error) {
	if e.config.Cache == nil {
		return nil, nil
	}
	cached, ok := e.config.Cache.Workflow(name)
	if !ok || !e.collectionCandidate(cached) {
		return nil, nil
	}
	if err := e.collectionRead(ctx); err != nil {
		return nil, err
	}
	w, err := e.config.Workflows.Get(ctx, cached.Name, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if w.UID != cached.UID || !e.collectionCandidate(w) {
		return nil, nil
	}
	return w, nil
}

func (e *Executor) collectionCandidate(w *wf.Workflow) bool {
	if w.Spec.TTLStrategy == nil && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
		if until := collectionDeadline(w, true); !until.IsZero() && !e.config.Now().Before(until) {
			return false
		}
	}
	return w.Annotations[collectionIncompleteAnnotation] == "" && terminalWorkflow(w) && w.Labels[nativebinding.EngineLabel] == nativebinding.EngineValue && (w.Spec.TTLStrategy == nil || slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || pendingResumeAvailability(w))
}

func (e *Executor) restoreCollection(ctx context.Context, r stateport.Run, w *wf.Workflow) error {
	var child *childObservation
	var err error
	if scheduledChildRun(r) {
		child, err = e.loadChild(ctx, r.ID)
		if err != nil {
			return err
		}
	}
	b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()})
	e.track(b, r.Admission.Plan, trackingSeed{child: child, completed: true, archiveOnly: true, historical: w.Spec.TTLStrategy == nil && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer)})
	return nil
}

func collectionAllowed(w *wf.Workflow, historical bool) bool {
	return terminalWorkflow(w) && (slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) || historical && w.Spec.TTLStrategy == nil)
}

func (e *Executor) releaseCollected(ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow) error {
	if e.config.Runs == nil {
		return errCollectionStore
	}
	owner := e
	if e.live != nil {
		owner = e.live
	}
	owner.resumeMu.Lock()
	defer owner.resumeMu.Unlock()
	historical := w.Spec.TTLStrategy == nil && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer)
	var mutationErr error
	retryErr := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		mutationErr = e.releaseCollectedAttempt(ctx, b, w.Name, historical)
		return mutationErr
	})
	// The native retry helper can discard a deadline error without a conflict.
	if retryErr != nil {
		return retryErr
	}
	return mutationErr
}

func (e *Executor) releaseCollectedAttempt(ctx context.Context, b nativebinding.RunBinding, name string, historical bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	live, err := e.config.Workflows.Get(ctx, name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if err := e.verifyObserved(ctx, b, live); err != nil {
		return err
	}
	if !collectionAllowed(live, historical) {
		return e.recordResumeAvailability(ctx, b, live)
	}
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	if err := e.deleteCollectedPods(ctx, b, live); err != nil {
		return err
	}
	finalizers := slices.DeleteFunc(slices.Clone(live.Finalizers), func(f string) bool { return f == nativebinding.RecordFinalizer })
	patch := []map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": b.Workflow.UID},
		{"op": "replace", "path": "/metadata/resourceVersion", "value": live.ResourceVersion},
		{"op": "add", "path": "/metadata/finalizers", "value": finalizers},
	}
	if r.Status == stepmodel.RunCancelled {
		patch = append(patch, map[string]any{"op": "add", "path": "/spec/ttlStrategy", "value": &wf.TTLStrategy{SecondsAfterCompletion: new(int32(0))}})
	} else if live.Spec.TTLStrategy == nil {
		patch = append(patch, map[string]any{"op": "add", "path": "/spec/ttlStrategy", "value": &wf.TTLStrategy{SecondsAfterCompletion: new(workflowRetentionSeconds)}})
	}
	if e.config.Progress != nil && live.Status.Phase != wf.WorkflowSucceeded {
		patch = append(patch, map[string]any{"op": "add", "path": "/metadata/annotations/oberth.ci~1resume-observation-pending", "value": b.RunID})
	}
	body, _ := json.Marshal(patch)
	live, err = e.config.Workflows.Patch(ctx, PatchRequest{Name: live.Name, Body: body})
	if err != nil {
		return err
	}
	return e.recordResumeAvailability(ctx, b, live)
}

func prepareCollection(w *wf.Workflow) {
	if w.Spec.TTLStrategy == nil {
		w.Spec.TTLStrategy = &wf.TTLStrategy{SecondsAfterCompletion: new(workflowRetentionSeconds)}
	}
	if w.Spec.PodGC != nil {
		// Pod deletion belongs to archive collection, including when the
		// author requested earlier Pod GC. Completed Workflows are not reconciled
		// again by Argo, so no post-completion policy restoration is attempted.
		w.Spec.PodGC = &wf.PodGC{Strategy: wf.PodGCOnWorkflowCompletion, LabelSelector: &meta.LabelSelector{MatchExpressions: []meta.LabelSelectorRequirement{
			{Key: collectionHoldLabel, Operator: meta.LabelSelectorOpExists},
			{Key: collectionHoldLabel, Operator: meta.LabelSelectorOpDoesNotExist},
		}}}
	}
}

func (e *Executor) bindCollection(ctx context.Context, t *tracking) error {
	if e.config.Runs == nil || e.config.Progress == nil {
		return errCollectionStore
	}
	r, err := e.config.Runs.Run(ctx, t.binding.RunID)
	if err != nil {
		return err
	}
	if !terminalChild(r) {
		return errArchivePending
	}
	b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()})
	if b.Workflow != t.binding.Workflow || b.RunID != t.binding.RunID {
		return ownership(nil)
	}
	var child *childObservation
	if scheduledChildRun(r) {
		child, err = e.loadChild(ctx, r.ID)
		if err != nil {
			return err
		}
	}
	e.mu.Lock()
	t.binding, t.plan, t.child = b, r.Admission.Plan.Clone(), child
	e.mu.Unlock()
	return nil
}
