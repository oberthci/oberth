package argojob

import (
	"context"
	"errors"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

// Process failures carry only numeric identities and kernel state, never argv.
func holdProcessFailure(reason, detail string) *publicerr.Error {
	if reason == "hold processes remain" && detail == "" {
		reason, detail = "hold scan unavailable; retry resume", "Cleanup ended before a complete process scan."
	}
	remedy := "Resume stops held processes; retry after they exit, or abandon the hold if they cannot be stopped."
	if reason == "hold scan unavailable; retry resume" {
		remedy = "Retry resume; if process inspection stays unavailable, abandon the hold and check the container's procfs."
	}
	err := publicerr.New(publicerr.InvalidTransition, reason, remedy, nil)
	err.ID, err.Detail = "hold_processes_remain", detail
	return err
}

func holdProcessReply(frame holdFrame) error {
	reason := frame.Reason
	if reason != "hold processes remain" && reason != "hold scan unavailable; retry resume" {
		reason = "hold processes remain"
	}
	failure := holdProcessFailure(reason, frame.Detail)
	if frame.Remedy == model.HoldAbandonRemedy {
		return holdActionError(failure)
	}
	return failure
}

func sweepHoldProcesses(ctx context.Context, scan func(context.Context) (string, error)) error {
	remaining, failures := "", 0
	var failure *publicerr.Error
	for ctx.Err() == nil {
		observation, err := scan(ctx)
		remaining = observation
		if err != nil {
			if !errors.As(err, &failure) {
				failure = holdProcessFailure("hold scan unavailable; retry resume", err.Error())
			}
			failures++
			if failures == 3 || !waitHoldRecovery(ctx, 500*time.Millisecond) {
				return failure
			}
			continue
		}
		failure = nil
		// Even an empty result cannot grant dispatch after its scan budget ended.
		if ctx.Err() != nil {
			return holdProcessFailure("hold scan unavailable; retry resume", "Cleanup ended before a complete empty sweep. Last observation: "+remaining)
		}
		if remaining == "" {
			return nil
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if failure != nil {
		return failure
	}
	return holdProcessFailure("hold processes remain", remaining)
}
