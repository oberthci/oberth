package argojob

import (
	"context"

	"github.com/oberthci/oberth/internal/nativebinding"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const cancelQueuePrefix = "cancel:"

// Cancel applies a user's saved stop and wakes observation. Native shutdowns
// made by resume and child owners leave observation to those owners.
func (e *Executor) Cancel(ctx context.Context, b nativebinding.RunBinding, force bool) error {
	var err error
	if force {
		err = e.Terminate(ctx, b)
	} else {
		err = e.Stop(ctx, b)
	}
	if err == nil {
		e.queue.Add(cancelQueuePrefix + b.RunID)
	}
	return err
}

// The observer processes the wake after its current owner has finished setting
// any refusal. Recovery never re-enters a native shutdown's caller or its lock.
// A live workflow keeps its tracker and its saved stop mode; only an ended one
// has no further notice to finish the run.
func (e *Executor) recoverCancellation(ctx context.Context, id string) error {
	ctx, cancel := context.WithTimeout(ctx, e.config.ObservationTimeout)
	defer cancel()
	r, err := e.config.Runs.Run(ctx, id)
	if err != nil || terminalChild(r) {
		return err
	}
	w, err := e.config.Workflows.Get(ctx, r.Origin.WorkflowName, meta.GetOptions{})
	if err != nil || !terminalWorkflow(w) {
		return err
	}
	if scheduledChildRun(r) {
		return e.recordChild(ctx, w)
	}
	return e.restore(ctx, r)
}
