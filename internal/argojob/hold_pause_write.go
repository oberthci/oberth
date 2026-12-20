package argojob

import (
	"context"
	"errors"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var errHoldPauseConflict = errors.New("workflow write conflict")

func (e *Executor) holdPauseWriteError(ctx context.Context, w *wf.Workflow, err error) error {
	if apierrors.IsConflict(err) {
		return errors.Join(errHoldPauseConflict, err)
	}
	if apierrors.IsInvalid(err) {
		// JSON Patch test failures are 422. A fresh version on the same
		// Workflow proves the controller could invalidate this write.
		fresh, getErr := e.config.Workflows.Get(ctx, w.Name, meta.GetOptions{})
		if getErr == nil && fresh != nil && fresh.UID == w.UID && fresh.ResourceVersion != w.ResourceVersion {
			return errors.Join(errHoldPauseConflict, err)
		}
	}
	return err
}
