package argojob

import "time"

func (o *holdOwner) timeLeft() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	return max(0, o.remainingLocked())
}

func (o *holdOwner) remainingLocked() time.Duration {
	now := o.runtime.now()
	if !o.pausedAt.IsZero() {
		now = o.pausedAt
	}
	return o.deadline.Sub(now)
}

// The helper owns the pause until an observed change or explicit rerun clears
// it. Observer latency is not time available to the caller; native deadlines
// and cancellation still belong to the Pod and Workflow.
func (o *holdOwner) waitLocked(paused bool) {
	if paused == !o.pausedAt.IsZero() {
		return
	}
	if paused {
		o.pausedAt = o.runtime.now()
	} else {
		o.deadline = o.deadline.Add(o.runtime.now().Sub(o.pausedAt))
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
		return nil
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
