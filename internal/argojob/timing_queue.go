package argojob

import (
	"context"
	"strings"
	"time"
)

// NUL cannot occur in a native object name. Receipt work shares the existing
// observer queue, while avoiding native reads solely for a scheduled flush.
const timingQueuePrefix = "\x00receipt:"

func timingQueueKey(name string) string { return timingQueuePrefix + name }

func (e *Executor) processTiming(parent context.Context, key string) bool {
	name, ok := strings.CutPrefix(key, timingQueuePrefix)
	if !ok {
		return false
	}
	defer e.queue.Forget(key)
	if e.drainTiming(parent, name) {
		return true
	}
	e.timings.mu.Lock()
	owner := e.timings.owners[name]
	if owner == nil || owner.owner != e {
		e.timings.mu.Unlock()
		return true
	}
	t := &tracking{binding: owner.binding}
	sealed := owner.sealed
	e.timings.mu.Unlock()
	ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
	defer cancel()
	var err error
	if sealed {
		err = e.sealTiming(ctx, t)
	} else {
		err = e.flushTiming(ctx, t, false)
	}
	if err != nil {
		e.logError(ctx, t.binding.RunID, err)
		e.queue.AddAfter(key, time.Second)
	}
	return true
}
