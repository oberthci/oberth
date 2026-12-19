package argojob

import (
	"context"
	"encoding/json"
	"maps"
	"slices"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/nativebinding"
	"github.com/oberthci/oberth/internal/publicerr"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// holdGoOnAnnotation names held nodes whose release lets the run go on without
// a fix (#2618): such a node never pauses the run, and leaves a pause it is in.
// Its release then ends only the step, and the run goes on as without a pause.
const holdGoOnAnnotation = "oberth.ci/hold-go-on"

// HoldGoOn marks a live hold "go on without a fix" before its release. It is
// written before the release, so the observer never reads the released step as
// the end of the run.
func (e *Executor) HoldGoOn(ctx context.Context, b nativebinding.RunBinding, h model.LiveHold) error {
	if err := e.verifyHold(ctx, b, h); err != nil {
		return err
	}
	w, err := e.config.Workflows.Get(ctx, b.Workflow.Name, meta.GetOptions{})
	if err != nil {
		return err
	}
	if err = verifyWorkflow(b, w); err != nil {
		return err
	}
	return e.markGoOn(ctx, b.RunID, w, h.NodeID)
}

func (e *Executor) markGoOn(ctx context.Context, runID string, w *wf.Workflow, node string) error {
	goOn := nodeList[string](w.Annotations, holdGoOnAnnotation)
	if slices.Contains(goOn, node) {
		return nil
	}
	if len(goOn) >= maxPausedHolds {
		return publicerr.New(publicerr.Conflict, "Too many held steps go on without a fix.", "Release with another category.", nil)
	}
	r, err := e.config.Runs.Run(ctx, runID)
	if err != nil {
		return err
	}
	annotations := maps.Clone(w.Annotations)
	raw, err := json.Marshal(append(goOn, node))
	if err != nil {
		return err
	}
	annotations[holdGoOnAnnotation] = string(raw)
	var changes []map[string]any
	if _, paused := w.Annotations[holdPauseAnnotation]; paused {
		dropPausedHold(annotations, node)
		changes = append(changes, map[string]any{"op": "add", "path": "/spec/suspend", "value": suspendWithout(annotations, r.Admission.Workflow.Spec.Suspend)})
	}
	changes = append(changes, map[string]any{"op": "add", "path": "/metadata/annotations", "value": annotations})
	if _, err = e.patchUpstream(ctx, w, changes); err != nil {
		return err
	}
	e.config.Logger.Info("held step goes on without a fix", "run", runID, "workflow", w.Name, "node", node)
	return nil
}
