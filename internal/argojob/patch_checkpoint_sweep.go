package argojob

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	meta "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const checkpointSweepInterval = 10 * time.Minute
const checkpointSweepTimeout = time.Minute
const checkpointUnresolvedPasses = 3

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

func (e *Executor) retainCheckpoint(parent context.Context, id, name string) (bool, error) {
	ctx, cancel := context.WithTimeout(parent, e.config.ObservationTimeout)
	defer cancel()
	if id == "" {
		var err error
		id, err = e.checkpointOwner(ctx, name)
		if err != nil || id == "" {
			return e.unresolvedCheckpoint(parent, name, err)
		}
	}
	e.mu.Lock()
	delete(e.checkpointUnresolved, name)
	e.mu.Unlock()
	r, err := e.config.Runs.Run(ctx, id)
	if publicerr.Classify(err).Code() == publicerr.NotFound {
		return false, nil
	}
	if err != nil {
		return true, err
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

// CheckpointName is a one-way digest, not a run id. Invalid legacy files
// therefore need a history search; valid contents already use direct Run lookup.
// Bound unresolved ownership to three observations so long histories cannot
// keep invalid files consuming checkpoint capacity forever.
func (e *Executor) checkpointOwner(ctx context.Context, name string) (string, error) {
	q := stateport.RunFilter{Limit: 200}
	for {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		rows, err := e.config.Runs.Runs(ctx, q)
		if err != nil {
			return "", err
		}
		for _, r := range rows {
			if assistpatch.CheckpointName(r.ID) == name {
				return r.ID, nil
			}
		}
		if len(rows) < q.Limit {
			return "", nil
		}
		q.Cursor = rows[len(rows)-1].ID
	}
}

func (e *Executor) unresolvedCheckpoint(ctx context.Context, name string, err error) (bool, error) {
	if ctx.Err() != nil {
		return true, ctx.Err()
	}
	e.mu.Lock()
	if e.checkpointUnresolved == nil {
		e.checkpointUnresolved = map[string]int{}
	}
	e.checkpointUnresolved[name]++
	passes := e.checkpointUnresolved[name]
	if passes >= checkpointUnresolvedPasses {
		delete(e.checkpointUnresolved, name)
	}
	e.mu.Unlock()
	if passes < checkpointUnresolvedPasses {
		return true, err
	}
	e.config.Logger.WarnContext(ctx, "assist checkpoint owner unresolved; quarantining", "file", name, "passes", passes, "error", err)
	return false, nil
}
