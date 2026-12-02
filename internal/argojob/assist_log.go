package argojob

import (
	"context"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/runlog"
)

func (e *Executor) retainAssist(ctx context.Context, q HoldResumeRequest, w *wf.Workflow) error {
	if e.config.Logs == nil {
		return nil
	}
	cycle, err := e.config.Runs.AssistCycle(ctx, patchCycleQuery(q))
	if err != nil {
		return err
	}
	banner, err := e.config.Runs.AssistBanner(ctx, patchCycleQuery(q))
	if err != nil {
		return err
	}
	entry := runlog.ContainerLog{NodeID: q.Hold.NodeID, Step: q.Hold.Step, PodUID: q.Hold.PodUID, PodName: q.Hold.PodName, Namespace: w.Namespace, Container: "main", Main: true}
	source, err := e.OpenLog(ctx, q.Binding, entry, false)
	if err != nil {
		return err
	}
	return e.config.Logs.Assist(ctx, q.Binding.RunID, entry, runlog.AssistCapture{Source: source, Sequence: cycle.Sequence, Banner: banner, PreviousExit: new(q.Hold.OriginalExit)})
}
