package argojob

import (
	"context"
	"fmt"
	"time"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
)

func Reasons() []string {
	return []string{reasonWaitFailed, reasonCollectionIncomplete, reasonCollectionDeferred, reasonPodRefused, reasonNotReached, reasonRunFailed, reasonFailed, reasonDeleted, reasonObserve, reasonKeep, reasonWaiting, reasonNode, reasonLock, fmt.Sprintf(reasonSyncLimit, "heavy-go"), fmt.Sprintf(reasonMutex, "release"), reasonRunSlot, reasonImage, reasonStarting, reasonBeforeStart, reasonHeld, reasonOOM, reasonDeadline, reasonSource, reasonSecret, reasonDeliveryEvidence, reasonInit, reasonShutdown, reasonDisrupted, reasonEvicted, reasonScratchLimit, reasonPlatformVolumeLimit, reasonContainerStorageLimit, reasonPodStorageLimit, reasonStopped, reasonSkipped, reasonOmitted, reasonUnknown, reasonPassed, reasonRunning, fmt.Sprintf(reasonExit, int32(-2147483648))}
}

// ReleaseCollected exposes the native mutation without the observer queue.
func ReleaseCollected(e *Executor, ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow) error {
	return e.releaseCollected(ctx, b, w)
}

// RecoverCollectedAvailability exercises startup and native watch discovery.
func RecoverCollectedAvailability(e *Executor, ctx context.Context, name string) (bool, error) {
	if err := e.recover(ctx); err != nil {
		return false, err
	}
	return e.collector.resumeCollection(ctx, name), nil
}

func ReviewArchivePasses(e *Executor, ctx context.Context, b nativebinding.RunBinding) (bool, int, error) {
	t := &tracking{binding: b, archiveOnly: true, completed: true, captures: map[string]bool{}}
	e.tracked[b.Workflow.Name] = t
	var err error
	for range 3 {
		err = e.observeArchive(ctx, t)
		if job, ok := e.nextCapture(); ok {
			e.captureBatch(ctx, job)
		}
		if t.settled {
			break
		}
	}
	ready, readyErr := e.archiveReady(ctx, t)
	if readyErr != nil {
		return false, 0, readyErr
	}
	if ready && !t.settled {
		t.collectionUntil = e.config.Now().Add(-1)
		e.settleExpiredCollection(ctx, t)
	}
	return ready, len(t.pending), err
}

// Exercise the real expiry path after inventory commits its empty-source handoff.
func ReviewExpiredArchivePasses(e *Executor, ctx context.Context, b nativebinding.RunBinding) (bool, int, error) {
	t := &tracking{binding: b, archiveOnly: true, completed: true, captures: map[string]bool{}}
	e.tracked[b.Workflow.Name] = t
	err := e.observeArchive(ctx, t)
	ready, readyErr := e.archiveReady(ctx, t)
	if readyErr != nil || !ready {
		return ready, len(t.pending), readyErr
	}
	now := e.config.Now()
	e.config.Now = func() time.Time { return now }
	t.collectionUntil = now.Add(-1)
	for range 3 {
		e.settleExpiredCollection(ctx, t)
		// Advance the clock to the scheduled release retry; the original deadline remains.
		now = t.archiveRetryAt
		if job, ok := e.nextCapture(); ok {
			e.captureBatch(ctx, job)
		}
		if t.settled {
			break
		}
	}
	return ready, len(t.pending), err
}

func (e *Executor) CaptureForTest(ctx context.Context) {
	for {
		job, ok := e.nextCapture()
		if !ok {
			return
		}
		e.captureBatch(ctx, job)
	}
}

func (e *Executor) ProcessCollectedForTest(ctx context.Context, name string) {
	e.collector.process(ctx, name)
}
