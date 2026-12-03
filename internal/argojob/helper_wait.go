package argojob

import "time"

// The observer renews this lease while a sibling is the only resume blocker.
// Losing the observer resumes the countdown without extending native deadlines.
const holdWaitLease = 5 * time.Second

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

func (o *holdOwner) timeLeft() time.Duration {
	o.mu.Lock()
	defer o.mu.Unlock()
	return max(0, o.deadline.Sub(o.runtime.now()))
}

func (o *holdOwner) waitLocked(lease time.Duration) {
	now := o.runtime.now()
	previous := maxTime(now, o.pauseUntil)
	o.pauseUntil = now.Add(lease)
	o.deadline = o.deadline.Add(o.pauseUntil.Sub(previous))
	if lease == 0 {
		select {
		case o.deadlineChanged <- struct{}{}:
		default:
		}
	}
}
