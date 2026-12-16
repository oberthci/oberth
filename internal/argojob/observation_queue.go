package argojob

import (
	"context"
	"errors"
	"strings"
)

func (e *Executor) process(ctx context.Context, name string) {
	if ctx.Err() != nil {
		return
	}
	if name, stop := strings.CutPrefix(name, stopQueuePrefix); stop {
		e.stopCurrent(ctx, name)
		return
	}
	if id, cancelled := strings.CutPrefix(name, cancelQueuePrefix); cancelled {
		if err := e.recoverCancellation(ctx, id); err != nil {
			e.logError(ctx, id, err)
		}
		return
	}
	if e.processTiming(ctx, name) {
		return
	}
	e.processObservation(ctx, name)
	e.stopCurrent(ctx, name)
}

func (e *Executor) processObservation(ctx context.Context, name string) {
	e.mu.Lock()
	t := e.tracked[name]
	e.mu.Unlock()
	if t == nil {
		e.discoverRun(ctx, name)
		return
	}
	if !e.collectionDue(ctx, t) {
		return
	}
	if e.settleExpiredCollection(ctx, t) {
		return
	}
	parent := ctx
	ctx = context.WithValue(ctx, observationLifetimeKey{}, parent)
	budget := e.observationBudget(t)
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	err := e.observe(ctx, t)
	if parent.Err() != nil {
		return
	}
	e.logObservation(ctx, t, err)
	// The finalizer retains the source while this name waits in the queue.
	// Read it once more before handing the terminal record to collection.
	if e.expired(t) {
		e.queue.Forget(name)
		e.finishTracking(ctx, t)
		return
	}
	if err == nil {
		e.observationSucceeded(ctx, t)
		return
	}
	if t.archiveOnly {
		e.collectionFailed(t, err)
		return
	}
	var readError *nativeReadError
	if t.completed && !errors.As(err, &readError) {
		t.refusals++
	}
	if t.refusals < observationAttempts {
		e.queue.AddRateLimited(name)
		return
	}
	e.queue.Forget(name)
	e.finishTracking(ctx, t)
}
