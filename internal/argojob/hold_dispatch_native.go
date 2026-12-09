package argojob

import (
	"cmp"
	"context"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/argoproj/argo-workflows/v4/workflow/packer"
	"github.com/oberthci/oberth/internal/model"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// The observer may not have closed the cycle yet. Read the controller's final
// receipt directly: the informer can still contain the pre-dispatch node.
func (e *Executor) nativeHoldDispatch(ctx context.Context, q HoldResumeRequest, id string) (bool, error) {
	receiptTurn := e.config.TaskResults != nil
	for {
		if receiptTurn {
			if recorded, _ := e.helperHoldDispatch(ctx, q, id); recorded {
				return true, nil
			}
			receiptTurn = false
			if !waitHoldRecovery(ctx, holdRecoveryPoll) {
				return false, ctx.Err()
			}
			continue
		}
		receiptTurn = e.config.TaskResults != nil
		results, pending, err := e.holdDispatchResults(ctx, q, nil)
		if err != nil {
			return false, err
		}
		if pending {
			if !waitHoldRecovery(ctx, holdRecoveryPoll) {
				return false, ctx.Err()
			}
			continue
		}
		return matchingHoldDispatch(results, q.Hold.Generation, id), nil
	}
}

func (e *Executor) holdDispatchResults(ctx context.Context, q HoldResumeRequest, outputs *wf.Outputs) ([]model.HoldResult, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	w, err := e.config.Workflows.Get(ctx, q.Binding.Workflow.Name, meta.GetOptions{})
	if err != nil {
		return nil, false, err
	}
	if err = e.verifyObserved(ctx, q.Binding, w); err != nil {
		return nil, false, err
	}
	w = w.DeepCopy()
	if err = packer.DecompressWorkflow(ctx, w); err != nil {
		return nil, false, err
	}
	if err = e.hydrateHoldNodes(ctx, w); err != nil {
		return nil, false, err
	}
	h := q.Hold
	n, ok := w.Status.Nodes[h.NodeID]
	if !ok {
		return nil, false, nil
	}
	if outputs == nil && !n.Phase.Completed() {
		return nil, true, nil
	}
	p, err := e.config.Pods.Get(ctx, h.PodName, meta.GetOptions{})
	if err != nil {
		return nil, false, err
	}
	if p == nil || !holdBindingMatches(w, n, p, h) {
		return nil, false, nil
	}
	h.Results = nil
	n.Outputs = cmp.Or(outputs, n.Outputs)
	readHoldResult(w, n, p, &h)
	return h.Results, false, nil
}

func matchingHoldDispatch(results []model.HoldResult, generation int64, id string) bool {
	for _, result := range results {
		if result.Generation == generation && result.OperationID == id && (result.Outcome == "passed" || result.Outcome == "failed") {
			return true
		}
	}
	return false
}
