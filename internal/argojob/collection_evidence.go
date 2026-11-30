package argojob

import (
	"context"
	"errors"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
	core "k8s.io/api/core/v1"
)

// The archive handoff must not make a retained terminal snapshot collectible
// before its evidence is durable. Completed evidence and unheld history need
// no repair; neither is rewritten during collection.
func (e *Executor) recordCollected(ctx context.Context, t *tracking, w *wf.Workflow, pods []*core.Pod) error {
	if !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer) {
		return nil
	}
	if e.config.Runs == nil || e.config.Progress == nil {
		return errors.New("native evidence store is unavailable")
	}
	r, err := e.config.Runs.Run(ctx, t.binding.RunID)
	if err != nil || r.EvidenceComplete {
		return err
	}
	steps, err := e.config.Runs.Steps(ctx, r.ID)
	if err != nil {
		return err
	}
	nodes, err := e.config.Progress.Nodes(ctx, r.ID)
	if err != nil {
		return err
	}
	snapshot := &tracking{binding: t.binding, plan: t.plan, previous: steps, previousNodes: nodes}
	o, err := e.project(ctx, snapshot, w, pods)
	if err != nil {
		return err
	}
	return e.saveObservation(ctx, snapshot, o)
}
