package argojob

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"time"
)

// Sealing drains the sequence fence under the existing observation budget.
// Collection handoff changes the registry owner before live retirement.
func (e *Executor) sealTiming(ctx context.Context, t *tracking) error {
	if e.config.Timing == nil {
		return nil
	}
	r := e.timings
	r.mu.Lock()
	owner := r.owners[t.binding.Workflow.Name]
	if owner == nil || owner.owner != e {
		r.mu.Unlock()
		return nil
	}
	if !owner.sealed && t.completed && !owner.until.IsZero() && e.config.Now().Before(owner.until) {
		owner.receiptOnly = true
		e.queue.AddAfter(timingQueueKey(t.binding.Workflow.Name), owner.until.Sub(e.config.Now()))
		e.queue.Add(timingQueueKey(t.binding.Workflow.Name))
		r.mu.Unlock()
		return nil
	}
	owner.closeTiming(e.config.Now())
	r.mu.Unlock()
	if err := e.loadTiming(ctx, t); err != nil {
		e.finishTimingSeal(ctx, owner, err)
		return err
	}
	r.mu.Lock()
	// Recovery may have loaded older open endpoints while the callback fence stayed sealed.
	owner.sealed = false
	owner.closeTiming(e.config.Now())
	batch := owner.batch()
	r.mu.Unlock()
	err := e.config.Timing.SaveNativeTiming(ctx, batch)
	// A failed final drain leaves the committed incomplete prefix; it creates no new lifetime.
	e.finishTimingSeal(ctx, owner, err)
	return err
}

// Keep a shutdown-cancelled seal for Run's existing uncancelled final drain.
func (e *Executor) finishTimingSeal(ctx context.Context, owner *timingOwner, err error) {
	if !observationCanceledByShutdown(ctx, err) {
		e.releaseTiming(owner)
	}
}

func (e *Executor) releaseTiming(owner *timingOwner) {
	e.timings.mu.Lock()
	defer e.timings.mu.Unlock()
	if e.timings.owners[owner.binding.Workflow.Name] == owner && owner.owner == e {
		e.timings.removeNodeOwner(owner)
		delete(e.timings.owners, owner.binding.Workflow.Name)
	}
}

// Once collection has released its native objects, only the receipt drain
// remains. It shares the existing queue and never reads or retains native work.
func (e *Executor) drainTiming(ctx context.Context, name string) bool {
	if e.config.Timing == nil {
		return false
	}
	r := e.timings
	r.mu.Lock()
	owner := r.owners[name]
	if owner == nil || owner.owner != e || !owner.receiptOnly {
		r.mu.Unlock()
		return false
	}
	t := &tracking{binding: owner.binding, completed: true}
	expired := owner.sealed || !e.config.Now().Before(owner.until)
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	var err error
	if expired {
		err = e.sealTiming(ctx, t)
	} else {
		err = e.flushTiming(ctx, t, false)
	}
	if err != nil {
		e.logError(ctx, t.binding.RunID, err)
		e.queue.AddAfter(timingQueueKey(name), time.Second)
	}
	return true
}

func (t *timingOwner) closeTiming(at time.Time) {
	if t.sealed {
		return
	}
	if !t.until.IsZero() && at.After(t.until) {
		at = t.until
	}
	t.sealed, t.receiptOnly, t.changed = true, true, true
	t.workflow.Omitted.Attempts += uint64(len(t.pendingPods))
	clear(t.pendingPods)
	t.workflow.Sequence++
	t.workflow = closeTimingValue(t.workflow, at, t.finished)
	for key, value := range t.steps {
		value = closeTimingValue(value, at, t.finished)
		value.Sequence = t.workflow.Sequence
		t.setRow(key, stateport.BoundNativeTiming(value, key))
		t.dirty[key] = true
	}
	t.workflow = stateport.BoundNativeTiming(t.workflow, "")
}

func closeTimingValue(value stepmodel.NativeTiming, at time.Time, finished bool) stepmodel.NativeTiming {
	value = value.Clone()
	value.Cutoff = retainedTimingEndpoint(value.Cutoff, new(at))
	for i := range value.Causes {
		value.Causes[i].Open = false
	}
	if !finished {
		for i := range value.Sources {
			source := &value.Sources[i]
			if source.Healthy {
				value.Gaps = append(value.Gaps, stepmodel.NativeObservationGap{Source: source.Source, From: source.LastTrusted, Until: value.Cutoff})
			}
			source.Healthy, source.Unknown = false, true
		}
	}
	return value
}

func (t *timingOwner) accepts() bool {
	if !t.sealed && !t.until.IsZero() && !t.owner.config.Now().Before(t.until) {
		t.closeTiming(t.until)
		t.owner.queue.Add(timingQueueKey(t.binding.Workflow.Name))
	}
	return !t.sealed
}

func (e *Executor) untrackTiming(name string) {
	if e.config.Timing == nil {
		return
	}
	e.timings.mu.Lock()
	defer e.timings.mu.Unlock()
	if owner := e.timings.owners[name]; owner != nil && owner.owner == e {
		owner.closeTiming(e.config.Now())
		e.queue.Add(timingQueueKey(name))
	}
}
