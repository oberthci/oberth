package argojob

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const checkpointSweepInterval = 10 * time.Minute
const checkpointSweepTimeout = time.Minute

// One lifetime-owned worker prevents overlap between periodic passes and joins
// cancellation. Slow lookups neither occupy the observation queue nor hold the
// checkpoint mutex; the entire pass shares one deadline.
func (e *Executor) runCheckpointSweeps(ctx context.Context, ticks <-chan time.Time) {
	for {
		if err := e.sweepCheckpoints(ctx); err != nil && ctx.Err() == nil {
			e.logError(ctx, "checkpoint sweep", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticks:
		}
	}
}

func (e *Executor) sweepCheckpoints(parent context.Context) error {
	if e.config.PatchStore == nil || e.config.Runs == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(parent, checkpointSweepTimeout)
	defer cancel()
	return e.config.PatchStore.Sweep(ctx, e.retainCheckpoint)
}

func (e *Executor) retainCheckpoint(parent context.Context, id, _ string) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
	defer cancel()
	r, err := e.config.Runs.Run(ctx, id)
	if publicerr.Classify(err).Code() == publicerr.NotFound {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if terminalChild(r) && r.Assistance.Count > 0 {
		return e.retainedCheckpoint(r), nil
	}
	if !terminalChild(r) || e.config.Workflows == nil {
		return true, nil
	}
	w, err := e.config.Workflows.Get(ctx, r.Origin.WorkflowName, meta.GetOptions{})
	if apierrors.IsNotFound(err) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	if string(w.UID) != r.Origin.NativeUID() {
		return false, nil
	}
	return !terminalWorkflow(w) || e.collectionCandidate(w), nil
}

func (e *Executor) retainedCheckpoint(r stateport.Run) bool {
	return terminalChild(r) && r.Assistance.Count > 0 && r.Assistance.Patch.State == "sealed" && r.FinishedAt != nil && e.config.Now().Before(r.FinishedAt.Add(time.Duration(workflowRetentionSeconds)*time.Second))
}
