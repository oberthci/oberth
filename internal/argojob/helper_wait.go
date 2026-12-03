package argojob

import "time"

// Pause time is cumulative across sibling waits and rerun generations.
const maxHoldPause = 4 * time.Hour

func (o *holdOwner) timeLeft() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	return max(0, o.remainingLocked())
}

func (o *holdOwner) remainingLocked() time.Duration {
	wall := o.runtime.now()
	now := wall
	if !o.pausedAt.IsZero() {
		if now.Sub(o.pausedAt) < maxHoldPause-o.pausedFor {
			now = o.pausedAt
		} else {
			o.waitLocked(false)
		}
	}
	return min(o.deadline.Sub(now), o.since.Add(4*time.Hour).Sub(wall))
}

// Sibling waits preserve the idle budget, bounded by four hours from the
// original failure across all generations. Native deadlines still apply.
func (o *holdOwner) waitLocked(paused bool) {
	if paused == !o.pausedAt.IsZero() {
		return
	}
	if paused {
		if o.pausedFor >= maxHoldPause {
			return
		}
		o.pausedAt = o.runtime.now()
	} else {
		elapsed := min(o.runtime.now().Sub(o.pausedAt), maxHoldPause-o.pausedFor)
		o.deadline = o.deadline.Add(elapsed)
		o.pausedFor += elapsed
		o.pausedAt = time.Time{}
	}
	select {
	case o.deadlineChanged <- struct{}{}:
	default:
	}
}

func (o *holdOwner) expiryTimer() <-chan time.Time {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.rerun != nil {
		return nil
	}
	remaining := o.remainingLocked()
	if !o.pausedAt.IsZero() {
		remaining = min(o.deadline.Add(maxHoldPause-o.pausedFor).Sub(o.runtime.now()), o.since.Add(4*time.Hour).Sub(o.runtime.now()))
	}
	return o.runtime.after(max(0, remaining))
}

// An accepted authored rerun is governed by native deadlines, not the idle clock.
func (o *holdOwner) expire() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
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
