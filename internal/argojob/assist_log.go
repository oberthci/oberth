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
	query := patchCycleQuery(q)
	if q.commitPatch != nil {
		// The helper has staged the commit and has not accepted dispatch yet.
		query.Cycle.FixSHA = q.commitPatch.FixSHA
	}
	cycle, banner, err := e.config.Runs.AssistBanner(ctx, query)
	if err != nil {
		return err
	}
	entry := runlog.ContainerLog{NodeID: q.Hold.NodeID, Step: q.Hold.Step, PodUID: q.Hold.PodUID, PodName: q.Hold.PodName, Namespace: w.Namespace, Container: "main", Main: true}
	source, err := e.OpenLog(ctx, q.Binding, entry, false)
	var gap runlog.Gap
	if err != nil {
		if source != nil {
			_ = source.Close()
			source = nil
		}
		gap.Detail = err.Error()
	}
	return e.config.Logs.Assist(ctx, q.Binding.RunID, entry, runlog.AssistCapture{Source: source, Sequence: cycle.Sequence, Banner: banner, Gap: gap})
}
