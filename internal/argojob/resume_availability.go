package argojob

import (
	"context"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/stateport"
)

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
	fact.Available = resumeWindow(w, nil, e.config.Now()) == nil && !fact.Until.IsZero()
	return e.config.Progress.SaveProgress(ctx, b.RunID, stateport.Progress{Resume: &fact})
}
