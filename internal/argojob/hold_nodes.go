package argojob

import (
	"context"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
)

// Holds and verified live logs require the native attempt graph. Terminal log collection
// can instead verify its owned Pod without retrieving offloaded nodes.
func (e *Executor) unpackedHold(ctx context.Context, b nativebinding.RunBinding) (*wf.Workflow, error) {
	w, err := e.unpacked(ctx, b)
	if err != nil {
		return nil, err
	}
	if err = e.hydrateHoldNodes(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}

// Only a versioned read can replace offloaded status; informer nodes or Pod
// readiness cannot stand in for the native attempt graph. Work on owned copies
// so hydrating a hold never changes the cached or persisted Workflow.
func (e *Executor) hydrateHoldNodes(ctx context.Context, w *wf.Workflow) error {
	version := w.Status.OffloadNodeStatusVersion
	if version == "" {
		return ctx.Err()
	}
	if e.config.OffloadedNodes == nil {
		return resumeRefusal(ReasonResumeStart, "node status offloaded by Argo; nodes unavailable")
	}
	nodes, err := e.config.OffloadedNodes.Get(ctx, string(w.UID), version)
	if err := ctx.Err(); err != nil {
		return err
	}
	if err != nil || len(nodes) == 0 {
		return resumeRefusal(reasonResumeFinish, "node status offloaded by Argo; versioned read failed")
	}
	w.Status.Nodes = nodes.DeepCopy()
	w.Status.OffloadNodeStatusVersion = ""
	return nil
}
