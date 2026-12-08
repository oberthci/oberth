package argojob

import (
	"context"
	"errors"
	"fmt"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// The helper may exit before exec acknowledges the rerun. Its durable final
// receipt proves dispatch; an inspection exit or hold expiry alone cannot.
func (e *Executor) recordedHoldDispatch(ctx context.Context, q HoldResumeRequest, id string, cause error) error {
	h := q.Hold
	cycle, err := e.config.Runs.AssistCycle(ctx, patchCycleQuery(q))
	if err == nil && cycle.NativeUID == q.Binding.Workflow.UID && cycle.Generation == h.Generation && fmt.Sprintf("cycle-%d", cycle.Sequence) == id && cycle.FinishedAt != nil && cycle.Exit != nil {
		result := model.HoldResult{Generation: cycle.Generation, OperationID: id, Outcome: cycle.Outcome, ExitCode: *cycle.Exit}
		if (cycle.Outcome == "passed" || cycle.Outcome == "failed") && validHoldResult(result, h.Generation) {
			return nil
		}
	}
	recorded, nativeErr := e.nativeHoldDispatch(ctx, q, id)
	if recorded {
		return nil
	}
	return publicerr.New(publicerr.Unavailable, "fix dispatch unknown", "Read the current hold before explicitly requesting another fix.", errors.Join(cause, err, nativeErr))
}
