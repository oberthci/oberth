package argojob

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/assistpatch"
)

func (o *holdOwner) timeLeft() time.Duration {
	o.mu.Lock()
	defer o.unlock()
	return max(0, o.remainingLocked())
}

func (o *holdOwner) remainingLocked() time.Duration {
	return o.remainingAtLocked(o.runtime.now())
}

func (o *holdOwner) remainingAtLocked(wall time.Time) time.Duration {
	now := wall
	if !o.pausedAt.IsZero() {
		now = o.pausedAt
	}
	return min(o.deadline.Sub(now), o.holdLimitAtLocked(wall))
}

func (o *holdOwner) holdLimitAtLocked(wall time.Time) time.Duration {
	return earlierDeadline(o.since.Add(admissioncontract.MaxHoldTTL), o.nativeDeadline).Sub(wall)
}

func earlierDeadline(a, b time.Time) time.Time {
	if a.IsZero() || !b.IsZero() && b.Before(a) {
		return b
	}
	return a
}

func (r holdRuntime) nativeDeadline(ctx context.Context) time.Time {
	var deadline time.Time
	if r.env != nil {
		if native, err := time.Parse(time.RFC3339Nano, r.env("ARGO_DEADLINE")); err == nil {
			deadline = earlierDeadline(deadline, native)
		}
	}
	deadline = earlierDeadline(deadline, r.podDeadline())
	if bound, ok := ctx.Deadline(); ok {
		deadline = earlierDeadline(deadline, bound)
	}
	return deadline
}

// The authenticated init records the live Pod deadline before main starts.
func (r holdRuntime) podDeadline() time.Time {
	deadline, _ := r.podTime(assistpatch.HoldDeadlineFile)
	return deadline
}

func (r holdRuntime) podTime(name string) (time.Time, error) {
	f, err := os.OpenFile(filepath.Join(r.timingRoot, name), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return time.Time{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 64 {
		return time.Time{}, os.ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(f, 64))
	if err != nil {
		return time.Time{}, err
	}
	return time.Parse(time.RFC3339Nano, string(raw))
}

// Server waits preserve the idle budget, bounded by four hours from the
// original failure across all generations. Native deadlines still apply.
func (o *holdOwner) waitLocked(paused bool) {
	if paused == !o.pausedAt.IsZero() {
		return
	}
	if paused {
		o.pausedAt = o.runtime.now()
	} else {
		elapsed := o.runtime.now().Sub(o.pausedAt)
		o.deadline = o.deadline.Add(elapsed)
		o.pausedAt = time.Time{}
	}
	select {
	case o.deadlineChanged <- struct{}{}:
	default:
	}
}

func (o *holdOwner) expiryTimer() <-chan time.Time {
	o.mu.Lock()
	defer o.unlock()
	if o.closed || o.rerun != nil {
		return nil
	}
	remaining := o.remainingLocked()
	if !o.pausedAt.IsZero() {
		remaining = o.holdLimitAtLocked(o.runtime.now())
	}
	return o.runtime.after(max(0, remaining))
}

// An accepted authored rerun is governed by native deadlines, not the idle clock.
func (o *holdOwner) expire() bool {
	o.mu.Lock()
	defer o.unlock()
	if o.closed || o.rerun != nil || o.remainingLocked() > 0 {
		return false
	}
	o.endReason, o.outcome = o.statusFrame("").ClockReason, "expired"
	o.closeLocked()
	return true
}

// Keep an outstanding timer; a timer spent during rerun needs rearming on failure.
func (o *holdOwner) resumeExpiryTimer(timer <-chan time.Time) <-chan time.Time {
	if timer != nil {
		return timer
	}
	return o.expiryTimer()
}

// The first explicit pickup replaces notice time with the full assist budget.
// A resume applies or stages before it captures, so those requests count too.
// A claim's estimate replaces that budget until the next request without one.
// It never shortens the window of work that is already running.
func (o *holdOwner) pickupLocked(r holdRequest, f holdFrame) holdFrame {
	switch r.Op {
	case "pickup", "exec", "rerun", "preview", "capture", "apply", "stage-commit":
	default:
		return f
	}
	if o.pickedUp && !o.estimated && r.ExpectS == nil {
		return f
	}
	o.offerLocked()
	now := o.runtime.now()
	if !o.pausedAt.IsZero() {
		now = o.pausedAt
	}
	budget := o.config.ttl
	if r.ExpectS != nil {
		seconds := min(max(1, *r.ExpectS), int64(budget/time.Second))
		budget = time.Duration(seconds) * time.Second
	}
	deadline := now.Add(budget)
	if o.workingLocked() && deadline.Before(o.deadline) {
		return f
	}
	o.pickedUp, o.estimated, o.deadline = true, r.ExpectS != nil, deadline
	select {
	case o.deadlineChanged <- struct{}{}:
	default:
	}
	return o.statusFrame(r.OperationID)
}

// An inspection, or a resume between its requests, keeps the window it opened.
func (o *holdOwner) workingLocked() bool {
	return len(o.children) > 0 || o.captured || o.stagingCommit || o.stagedCommit != nil
}

// The server offers once after discovery. Until then the existing hard caps
// bound the hold; passive probes never spend or renew the notice window.
func (o *holdOwner) offerLocked() {
	if !o.offeredAt.IsZero() {
		return
	}
	o.offeredAt = o.runtime.now()
	if !o.pickedUp {
		o.deadline = o.offeredAt.Add(min(o.config.ttl, o.config.notice))
		if !o.pausedAt.IsZero() {
			o.pausedAt = o.offeredAt
		}
		select {
		case o.deadlineChanged <- struct{}{}:
		default:
		}
	}
	saveTerminalResult(o.runtime.root, o.terminalResultLocked())
}

func (o *holdOwner) updateClockLocked(op string) {
	if op == "offer" {
		o.offerLocked()
		return
	}
	o.waitLocked(op == "pause")
}
