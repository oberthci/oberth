package argojob

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/nativebinding"
)

func (e *Executor) discoverRun(ctx context.Context, name string) {
	if e.drainTiming(ctx, name) {
		return
	}
	if e.collector != nil {
		e.collector.queue.Add(name)
	}
	e.discoverChild(ctx, name)
}

func (e *Executor) collectionDue(ctx context.Context, t *tracking) bool {
	if !t.archiveOnly {
		return true
	}
	if e.collector != nil {
		e.collectFinished(t)
		e.retire(t)
		return false
	}
	if delay := e.collectionDelay(t); delay > 0 {
		e.queue.AddAfter(t.binding.Workflow.Name, delay)
		return false
	}
	if err := e.startCollection(ctx, t); err != nil {
		e.collectionFailed(t, err)
		return false
	}
	return true
}

// Collection owns its tracking, retry queue, API reads and one copy worker.
// No collection wait consumes live observation or live capture capacity.
func (e *Executor) runCollection(ctx context.Context) {
	logsDone := e.startCaptureWorkers(ctx, 1)
	defer func() { <-logsDone }()
	for {
		name, closed := e.queue.Get()
		if closed {
			return
		}
		if e.processTiming(ctx, name) {
			e.queue.Done(name)
			continue
		}
		e.mu.Lock()
		t := e.tracked[name]
		e.mu.Unlock()
		if t == nil && e.drainTiming(ctx, name) {
			e.queue.Forget(name)
		} else if t == nil && !e.liveWatching(name) {
			if !e.resumeCollection(ctx, name) {
				e.queue.Forget(name)
			}
		} else if t != nil {
			e.process(ctx, name)
		}
		e.queue.Done(name)
	}
}

func (e *Executor) liveWatching(name string) bool {
	if e.live == nil {
		return false
	}
	e.live.mu.Lock()
	defer e.live.mu.Unlock()
	return e.live.tracked[name] != nil
}

func (e *Executor) collectFinished(t *tracking) {
	if e.collector == nil || !t.completed {
		return
	}
	historical := t.historical
	if e.config.Cache != nil {
		if w, ok := e.config.Cache.Workflow(t.binding.Workflow.Name); ok && string(w.UID) == t.binding.Workflow.UID {
			historical = w.Spec.TTLStrategy == nil && !slices.Contains(w.Finalizers, nativebinding.RecordFinalizer)
		}
	}
	seed := trackingSeed{child: t.child, completed: true, archiveOnly: true, historical: historical}
	if t.settled && !e.expired(t) {
		seed.timingUntil = t.evidenceUntil
	}
	e.collector.track(t.binding, t.plan, seed)
}
