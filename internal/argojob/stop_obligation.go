package argojob

import (
	"context"
	"errors"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"

	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// Existing native notifications, including informer startup replay, discover stops.
// This never reads historical run lists or restores an ended run's tracker.
const stopQueuePrefix = "stop:"

// Shutdown is not a failed stop: the saved obligation is replayed after restart.
func (e *Executor) stopCurrent(ctx context.Context, name string) {
	if ctx.Err() != nil {
		return
	}
	err := e.stopCurrentAttempt(ctx, name)
	if ctx.Err() != nil {
		return
	}
	if err == nil {
		e.queue.Forget(stopQueuePrefix + name)
		return
	}
	if e.failedStop(name, err) {
		e.logError(ctx, name, err)
	}
}

func (e *Executor) stopCurrentAttempt(ctx context.Context, name string) error {
	if e.config.Cache == nil || e.config.Runs == nil {
		return nil
	}
	w, ok := e.config.Cache.Workflow(name)
	if !ok {
		return nil
	}
	id := stopRunID(w)
	if id == "" {
		return nil
	}
	if _, refused := e.stopRefusals.Load(name); refused {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	return e.stopSaved(ctx, id, w)
}

func (e *Executor) stopSaved(ctx context.Context, id string, w *wf.Workflow) error {
	obligations, err := e.config.Runs.Obligations(ctx, id)
	if err != nil {
		return err
	}
	for _, o := range obligations {
		mode := wf.ShutdownStrategy(o.Value)
		if o.Kind != "stop" || (o.Value != stateport.ObligationStop && o.Value != stateport.ObligationTerminate) {
			continue
		}
		if w.Spec.Shutdown == wf.ShutdownStrategyTerminate || w.Spec.Shutdown == mode {
			return nil
		}
		r, err := e.config.Runs.Run(ctx, id)
		if err != nil {
			return err
		}
		b := runBinding(r.Admission, r.RepositoryID, nativebinding.Object{Namespace: r.Admission.Identity.Namespace, Name: r.Origin.WorkflowName, UID: r.Origin.NativeUID()})
		return e.cancel(ctx, b, mode)
	}
	return nil
}

func stopRunID(w *wf.Workflow) string {
	if terminalWorkflow(w) || w.Labels[nativebinding.EngineLabel] != nativebinding.EngineValue {
		return ""
	}
	id := w.Labels[nativebinding.RunLabel]
	if id == "" && w.Labels[nativebinding.NativeCronLabel] != "" {
		id = w.Name
	}
	return id
}

func (e *Executor) failedStop(name string, err error) bool {
	if apierrors.IsNotFound(err) || publicerr.Classify(err).Code() == publicerr.NotFound {
		e.queue.Forget(stopQueuePrefix + name)
		return false
	}
	if publicerr.Permanent(err) || !uncertain(err) || apierrors.IsForbidden(err) || errors.As(err, new(*nativebinding.Refusal)) {
		e.queue.Forget(stopQueuePrefix + name)
		_, already := e.stopRefusals.LoadOrStore(name, true)
		return !already
	}
	e.queue.AddRateLimited(stopQueuePrefix + name)
	return true
}
