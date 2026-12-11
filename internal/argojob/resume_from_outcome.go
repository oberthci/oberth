package argojob

import (
	"context"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/model"
)

// Native replacement attempts answer the accepted upstream cycle, even after
// its original helper Pod is gone. Later helper cycles keep their own receipts.
func (e *Executor) reportUpstreamCycles(ctx context.Context, t *tracking, w *wf.Workflow, holds []model.LiveHold) error {
	attempts, err := upstreamAttempts(w)
	if err != nil {
		return err
	}
	for id, a := range attempts {
		n, ok := w.Status.Nodes[id]
		if !ok || n.Type != wf.NodeTypePod {
			continue
		}
		result, ready := upstreamOutcome(n, holds)
		if !ready {
			continue
		}
		c, err := e.config.Runs.OpenAssistCycle(ctx, t.binding.RunID, id)
		if err != nil {
			return err
		}
		if c.Sequence != a.Cycle || c.NativeUID != t.binding.Workflow.UID || c.Actor == "" || result.PodUID == c.PodUID {
			continue
		}
		result.HeldNotice = model.HeldNotice{RunID: t.binding.RunID, Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation}
		if err := e.config.Reporter.HoldResult(ctx, result); err != nil {
			return err
		}
	}
	return nil
}

func upstreamOutcome(n wf.NodeStatus, holds []model.LiveHold) (model.LiveHold, bool) {
	switch n.Phase {
	case wf.NodeSucceeded:
		return model.LiveHold{State: "passed"}, true
	case wf.NodeFailed, wf.NodeError:
		d := diagnosis{}
		if nativeExit(&d, n) && d.exit != nil && *d.exit > 0 {
			return model.LiveHold{State: "failed", OriginalExit: *d.exit}, true
		}
		return model.LiveHold{State: "unknown"}, true
	}
	for _, h := range holds {
		if h.NodeID == n.ID && h.State == "held" && !h.AvailabilityUnknown {
			return model.LiveHold{HeldNotice: model.HeldNotice{PodUID: h.PodUID}, State: "failed", OriginalExit: h.OriginalExit}, true
		}
	}
	return model.LiveHold{}, false
}
