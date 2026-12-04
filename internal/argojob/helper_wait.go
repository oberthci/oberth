package argojob

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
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
	return min(o.deadline.Sub(now), o.since.Add(admissioncontract.MaxHoldTTL).Sub(wall))
}

// Native deadlines keep counting. An owner context bound takes precedence over
// the pause-adjusted idle deadline and absolute hold cap.
func (o *holdOwner) effectiveDeadline(ctx context.Context) time.Time {
	o.mu.Lock()
	defer o.unlock()
	now := o.runtime.now()
	deadline := now.Add(o.remainingAtLocked(now))
	if native, err := time.Parse(time.RFC3339Nano, o.runtime.env("ARGO_DEADLINE")); err == nil && !native.IsZero() && native.Before(deadline) {
		deadline = native
	}
	if bound, ok := ctx.Deadline(); ok && bound.Before(deadline) {
		deadline = bound
	}
	return deadline
}

// Sibling waits preserve the idle budget, bounded by four hours from the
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
	if o.rerun != nil {
		return nil
	}
	remaining := o.remainingLocked()
	if !o.pausedAt.IsZero() {
		remaining = o.since.Add(admissioncontract.MaxHoldTTL).Sub(o.runtime.now())
	}
	return o.runtime.after(max(0, remaining))
}

// An accepted authored rerun is governed by native deadlines, not the idle clock.
func (o *holdOwner) expire() bool {
	o.mu.Lock()
	defer o.unlock()
	if o.rerun != nil || o.remainingLocked() > 0 {
		return false
	}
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
