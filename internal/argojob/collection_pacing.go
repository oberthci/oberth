package argojob

import (
	"context"
	"errors"
	"time"

	"golang.org/x/time/rate"
)

const (
	collectionBatch       = 8
	collectionInterval    = 15 * time.Second
	CollectionClientQPS   = 5
	CollectionClientBurst = 1
	archiveRetryBase      = time.Minute
	archiveRetryMax       = time.Hour
)

var (
	errCollectionPending = errors.New("collection pass limit reached")
	errArchivePending    = errors.New("step logs are not archived")
)

// Collection has its own read budget; live observation keeps the server budget.
func (e *Executor) collectionRead(ctx context.Context) error { return e.collectionReads.Wait(ctx) }

func (e *Executor) collectionDelay(t *tracking) time.Duration {
	e.mu.Lock()
	defer e.mu.Unlock()
	now := e.config.Now()
	if now.Before(t.archiveRetryAt) {
		return t.archiveRetryAt.Sub(now)
	}
	if !now.Before(e.collectionWindow) {
		e.collectionWindow, e.collectionCount = now.Add(collectionInterval), 0
	}
	if e.collectionCount >= collectionBatch {
		return e.collectionWindow.Sub(now)
	}
	e.collectionCount++
	return 0
}

func (e *Executor) retryArchive(t *tracking, cause error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.retryArchiveLocked(t, cause)
}

// Release failures retain the existing backoff after archival has ended.
func (e *Executor) retryRelease(t *tracking, cause error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.retryCollectionLocked(t, cause, true)
}

func (e *Executor) retryArchiveLocked(t *tracking, cause error) {
	e.retryCollectionLocked(t, cause, false)
}

func (e *Executor) retryCollectionLocked(t *tracking, cause error, release bool) {
	t.lastError = cause.Error()
	if !release && e.collectionExpired(t) {
		// Capture completion cannot postpone release or move a cleanup retry.
		e.queue.Add(t.binding.Workflow.Name)
		return
	}
	delay := min(archiveRetryBase<<min(t.archiveFailures, 6), archiveRetryMax)
	if !release && !t.collectionUntil.IsZero() {
		delay = min(delay, t.collectionUntil.Sub(e.config.Now()))
	}
	t.archiveFailures++
	t.archiveRetryAt = e.config.Now().Add(delay)
	e.queue.AddAfter(t.binding.Workflow.Name, delay)
	e.config.Logger.Warn(reasonCollectionDeferred, "run_id", t.binding.RunID, "retry_after", delay.String(), "cause", cause)
}

func (e *Executor) archivePending(t *tracking, err error) {
	if errors.Is(err, errCollectionPending) {
		e.queue.AddAfter(t.binding.Workflow.Name, collectionInterval)
		return
	}
	e.mu.Lock()
	copying := t.capturing > 0 || len(t.pending) > 0
	e.mu.Unlock()
	if errors.Is(err, errArchivePending) && copying {
		e.queue.AddAfter(t.binding.Workflow.Name, time.Second)
		return
	}
	e.retryArchive(t, err)
}

func newCollectionReads() *rate.Limiter {
	return rate.NewLimiter(CollectionClientQPS, CollectionClientBurst)
}
