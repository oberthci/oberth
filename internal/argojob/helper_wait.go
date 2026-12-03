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
	now := o.runtime.now()
	if !o.pausedAt.IsZero() {
		if now.Sub(o.pausedAt) < maxHoldPause-o.pausedFor {
			now = o.pausedAt
		} else {
			o.waitLocked(false)
		}
	}
	return o.deadline.Sub(now)
}

// The helper owns a bounded pause even if the observer disappears. Native
// deadlines and cancellation still belong to the Pod and Workflow.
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
	if !o.pausedAt.IsZero() {
		return o.runtime.after(max(0, o.deadline.Add(maxHoldPause-o.pausedFor).Sub(o.runtime.now())))
	}
	return o.runtime.after(max(0, o.remainingLocked()))
}

func (o *holdOwner) expire() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.remainingLocked() > 0 {
		return false
	}
	o.closeLocked()
	return true
}
