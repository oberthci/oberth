package argojob

import (
	"context"
	"encoding/json"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
)

const resumeAvailabilityPending = "oberth.ci/resume-observation-pending"

func pendingResumeAvailability(w *wf.Workflow) bool {
	return w.Annotations[resumeAvailabilityPending] != "" && w.Annotations[resumeAvailabilityPending] == w.Labels[nativebinding.RunLabel]
}

func (e *Executor) recoverResumeAvailability(ctx context.Context, r stateport.Run, w *wf.Workflow) bool {
	if !pendingResumeAvailability(w) || collectionAllowed(w, false) {
		return false
	}
	b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()})
	if err := e.releaseCollected(ctx, b, w); err != nil {
		e.queue.AddRateLimited(w.Name)
	} else {
		e.queue.Forget(w.Name)
	}
	return true
}

// The deadline is shared with the live retry check, including ResumeMargin.
func resumeDeadline(w *wf.Workflow) time.Time {
	ttl, ok := workflowTTL(w)
	if !ok || w.Status.FinishedAt.IsZero() {
		return time.Time{}
	}
	return w.Status.FinishedAt.Add(ttl - ResumeMargin)
}

func (e *Executor) recordResumeAvailability(ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow) error {
	if e.config.Progress == nil {
		return nil
	}
	if err := e.verifyObserved(ctx, b, w); err != nil {
		return err
	}
	if w.Status.Phase != wf.WorkflowFailed && w.Status.Phase != wf.WorkflowError {
		return nil
	}
	fact := model.ResumeAvailability{UID: string(w.UID), Until: resumeDeadline(w)}
	// Collection has archived and removed completed Pods. Live action validation
	// still checks the current Workflow and Pods before accepting a retry.
	if e.config.Runs == nil {
		return errCollectionStore
	}
	r, err := e.config.Runs.Run(ctx, b.RunID)
	if err != nil {
		return err
	}
	_, err = PlanResume(ctx, ResumeInput{Predecessor: b, Sealed: r.Admission, Workflow: w, RunID: b.RunID, Commit: b.Revision.Commit, Now: e.config.Now()})
	fact.Available = err == nil
	if err := e.config.Progress.SaveProgress(ctx, b.RunID, stateport.Progress{Resume: &fact}); err != nil {
		return err
	}
	if !pendingResumeAvailability(w) {
		return nil
	}
	// Acknowledge only after storage accepts the fact. The release patch's
	// marker keeps this work discoverable across a crash or a lost write.
	body, _ := json.Marshal([]map[string]any{
		{"op": "test", "path": "/metadata/uid", "value": b.Workflow.UID},
		{"op": "replace", "path": "/metadata/resourceVersion", "value": w.ResourceVersion},
		{"op": "test", "path": "/metadata/annotations/oberth.ci~1resume-observation-pending", "value": b.RunID},
		{"op": "remove", "path": "/metadata/annotations/oberth.ci~1resume-observation-pending"},
	})
	_, err = e.config.Workflows.Patch(ctx, PatchRequest{Name: w.Name, Body: body})
	return err
}
