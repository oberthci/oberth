package argojob

import (
	"context"
	"slices"

	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// Argo's executor publishes the helper's final output before the controller
// reconciles node completion. The output proves only this bound dispatch.
func (e *Executor) helperHoldDispatch(ctx context.Context, q HoldResumeRequest, id string) (bool, error) {
	if e.config.TaskResults == nil {
		return false, nil
	}
	// Optional evidence must leave the recovery budget for helper/native reads.
	ctx, cancel := context.WithTimeout(ctx, holdRecoveryPoll)
	defer cancel()
	result, err := e.config.TaskResults.Get(ctx, q.Hold.NodeID, meta.GetOptions{})
	if err != nil {
		return false, err
	}
	b := q.Binding.Workflow
	if result == nil || result.Name != q.Hold.NodeID || result.Namespace != b.Namespace || result.Labels["workflows.argoproj.io/workflow"] != b.Name || !slices.ContainsFunc(result.OwnerReferences, func(o meta.OwnerReference) bool {
		return o.APIVersion == "argoproj.io/v1alpha1" && o.Kind == "Workflow" && o.Name == b.Name && string(o.UID) == b.UID
	}) || result.Outputs == nil {
		return false, nil
	}
	results, _, err := e.holdDispatchResults(ctx, q, result.Outputs)
	return matchingHoldDispatch(results, q.Hold.Generation, id), err
}
