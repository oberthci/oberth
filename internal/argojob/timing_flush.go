package argojob

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

const (
	timingFlushRows   = 64
	timingFlushWindow = 10 * time.Millisecond
)

// Align due runs to shared slots; elapsed-time cadence remains monotonic.
func (t *timingOwner) flushDelay(now time.Time) time.Duration {
	due := t.lastFlush.Add(time.Second)
	padding := due.Truncate(timingFlushWindow).Add(timingFlushWindow).Sub(due)
	return time.Second - now.Sub(t.lastFlush) + padding
}

// The registry mutex protects selection and snapshotting. Fences stay individual.
func (e *Executor) dueTimings(owner *timingOwner, fence bool) []*timingOwner {
	owners := []*timingOwner{owner}
	if fence || owner.sealed {
		return owners
	}
	rows := len(owner.dirty) + len(owner.dirtyDetails)
	for _, peer := range e.timings.owners {
		if len(owners) == stateport.NativeTimingBatchLimit {
			break
		}
		n := len(peer.dirty) + len(peer.dirtyDetails)
		if rows+n <= timingFlushRows && peer != owner && peer.dueTiming(e) {
			owners = append(owners, peer)
			rows += n
		}
	}
	return owners
}

func (t *timingOwner) dueTiming(e *Executor) bool {
	return t.owner == e && t.loaded && t.changed && !t.sealed && e.config.Now().Sub(t.lastFlush) >= time.Second
}

func (e *Executor) saveTimings(ctx context.Context, owners []*timingOwner, batches []stateport.NativeTimingBatch) error {
	if len(batches) > 1 {
		if err := e.config.Timing.SaveNativeTimings(ctx, batches); err == nil {
			for i, owner := range owners {
				e.ackTiming(owner, batches[i])
			}
			return nil
		}
	}
	// A rejected run must not prevent independent valid receipts from committing.
	// The same context bounds both the grouped attempt and its isolated writes.
	var requested error
	for i, owner := range owners {
		err := e.config.Timing.SaveNativeTiming(ctx, batches[i])
		if err == nil {
			e.ackTiming(owner, batches[i])
		} else if i == 0 {
			requested = err
		} else {
			e.logError(ctx, owner.binding.RunID, err)
			e.timings.mu.Lock()
			if e.timings.owners[owner.binding.Workflow.Name] == owner {
				owner.owner.queue.AddAfter(timingQueueKey(owner.binding.Workflow.Name), time.Second)
			}
			e.timings.mu.Unlock()
		}
	}
	return requested
}

func (e *Executor) ackTiming(owner *timingOwner, batch stateport.NativeTimingBatch) {
	e.timings.mu.Lock()
	defer e.timings.mu.Unlock()
	// A callback during the transaction keeps every later dirty row and gap.
	if owner.workflow.Sequence == batch.Workflow.Sequence {
		owner.changed = false
		clear(owner.dirty)
		clear(owner.dirtyDetails)
	}
	owner.lastFlush = e.config.Now()
}
