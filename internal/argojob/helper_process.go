package argojob

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

// Process failures carry only numeric identities and kernel state, never argv.
func holdProcessFailure(reason, detail string) *publicerr.Error {
	if reason == "hold processes remain" && detail == "" {
		reason, detail = "hold process scan unavailable", "Cleanup ended before a complete process scan."
	}
	remedy := "Resume stops held processes; retry after they exit, or abandon the hold if they cannot be stopped."
	if reason == "hold process scan unavailable" {
		remedy = "Retry resume; if process inspection stays unavailable, abandon the hold and check the container's procfs."
	}
	err := publicerr.New(publicerr.InvalidTransition, reason, remedy, nil)
	err.ID, err.Detail = "hold_processes_remain", detail
	return err
}

func holdProcessReply(frame holdFrame) error {
	switch frame.Reason {
	case "hold processes remain", "hold process scan unavailable":
		return holdProcessFailure(frame.Reason, frame.Detail)
	}
	return holdProcessFailure("hold processes remain", frame.Detail)
}

func sweepHoldProcesses(ctx context.Context, scan func(context.Context) (string, error)) error {
	remaining := ""
	for ctx.Err() == nil {
		observation, err := scan(ctx)
		remaining = observation
		if err != nil {
			return holdProcessFailure("hold process scan unavailable", err.Error())
		}
		// Even an empty result cannot grant dispatch after its scan budget ended.
		if ctx.Err() != nil {
			return holdProcessFailure("hold process scan unavailable", "Cleanup ended before a complete empty sweep. Last observation: "+remaining)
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
	return holdProcessFailure("hold processes remain", remaining)
}
