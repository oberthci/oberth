package argojob

import (
	"context"
	"fmt"

	wf "github.com/argoproj/argo-workflows/v4/pkg/apis/workflow/v1alpha1"
	"github.com/oberthci/oberth/internal/nativebinding"
)

func Reasons() []string {
	return []string{reasonCollectionIncomplete, reasonCollectionDeferred, reasonPodRefused, reasonNotReached, reasonRunFailed, reasonFailed, reasonDeleted, reasonObserve, reasonKeep, reasonWaiting, reasonNode, reasonLock, fmt.Sprintf(reasonSyncLimit, "heavy-go"), fmt.Sprintf(reasonMutex, "release"), reasonRunSlot, reasonImage, reasonStarting, reasonBeforeStart, reasonHeld, reasonOOM, reasonDeadline, reasonSource, reasonSecret, reasonDeliveryEvidence, reasonInit, reasonShutdown, reasonDisrupted, reasonEvicted, reasonScratchLimit, reasonPlatformVolumeLimit, reasonContainerStorageLimit, reasonPodStorageLimit, reasonStopped, reasonSkipped, reasonOmitted, reasonUnknown, reasonPassed, reasonRunning, fmt.Sprintf(reasonExit, int32(-2147483648))}
}

// ReleaseCollected exposes the native mutation without the observer queue.
func ReleaseCollected(e *Executor, ctx context.Context, b nativebinding.RunBinding, w *wf.Workflow) error {
	return e.releaseCollected(ctx, b, w)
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
