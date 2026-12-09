package argojob

import (
	"context"
	"errors"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"k8s.io/utils/clock"
)

// The helper may exit before exec acknowledges the rerun. Its durable final
// receipt proves dispatch; an inspection exit or hold expiry alone cannot.
func (e *Executor) recordedHoldDispatch(ctx, recovery context.Context, q HoldResumeRequest, id string) (bool, error) {
	h := q.Hold
	// Bound the lookup separately, leaving the rest for the service checkpoint.
	budget := holdRecordReserve / 2
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, deadline.Sub((clock.RealClock{}).Now())/2)
	}
	record, cancel := context.WithTimeout(ctx, budget)
	cycle, err := e.config.Runs.AssistCycle(record, patchCycleQuery(q))
	cancel()
	if err == nil && cycle.NativeUID == q.Binding.Workflow.UID && cycle.Generation == h.Generation && fmt.Sprintf("cycle-%d", cycle.Sequence) == id && cycle.FinishedAt != nil && cycle.Exit != nil {
		result := model.HoldResult{Generation: cycle.Generation, OperationID: id, Outcome: cycle.Outcome, ExitCode: *cycle.Exit}
		if (cycle.Outcome == "passed" || cycle.Outcome == "failed") && validHoldResult(result, h.Generation) {
			return true, nil
		}
	}
	recorded, nativeErr := e.nativeHoldDispatch(recovery, q, id)
	if recorded {
		return true, nil
	}
	return false, errors.Join(err, nativeErr)
}
