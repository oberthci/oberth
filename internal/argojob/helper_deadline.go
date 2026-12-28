package argojob

import (
	"context"
	"fmt"
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
)

func (r holdRuntime) startupDeadline() (time.Time, error) {
	if r.commandTimeout == 0 {
		return time.Time{}, nil
	}
	started, err := r.podTime(assistpatch.HoldStartFile)
	now := r.now()
	if err != nil || started.IsZero() || started.After(now) {
		return time.Time{}, fmt.Errorf("invalid native start time")
	}
	return started.Add(r.commandTimeout), nil
}

// Both the original and an explicitly requested rerun get the full command
// budget. Native termination is handled separately by the owning wait loop.
// The reported duration starts with the process; only the budget waits for launch.
func (r holdRuntime) commandResult(ctx context.Context, cmd *exec.Cmd, receipt *commandStart) <-chan holdCommandResult {
	result := make(chan holdCommandResult, 1)
	done := make(chan error, 1)
	started := receipt.startTime
	go func() { err := cmd.Wait(); receipt.finished(); done <- err }()
	go func() {
		if err, running := receipt.awaitLaunch(done); !running {
			result <- holdCommandResult{code: commandStatus(err), duration: max(time.Duration(0), r.now().Sub(started))}
			return
		}
		var deadline <-chan time.Time
		if r.commandTimeout > 0 {
			deadline = r.after(r.commandTimeout)
		}
		var completed holdCommandResult
		select {
		case err := <-done:
			completed.code = commandStatus(err)
		case <-deadline:
			// A completed child wins over a concurrently delivered timer.
			select {
			case err := <-done:
				completed.code = commandStatus(err)
			default:
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				completed.code, completed.timedOut = 124, true
				if r.quiesce != nil {
					ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
					completed.cleanupErr = r.quiesce(ctx)
					cancel()
				}
				if completed.cleanupErr == nil {
					<-done
				}
			}
		}
		completed.duration = max(time.Duration(0), r.now().Sub(started))
		result <- completed
	}()
	return result
}

func holdCommandTimeout(raw string) (time.Duration, error) {
	if raw == "" {
		return 0, nil
	}
	seconds, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || seconds <= 0 || seconds > int64((1<<63-1)/time.Second) {
		return 0, fmt.Errorf("invalid command deadline")
	}
	return time.Duration(seconds) * time.Second, nil
}
