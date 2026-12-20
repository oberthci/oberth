package argojob

import (
	"context"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

const gitWriteReason = "Git writes are disabled in holds"

func inspectionGitRefusal(r holdRequest, refusal string) holdFrame {
	err := model.HoldGitInspectionError(refusal)
	return holdFrame{Type: "refused", Generation: r.Generation, OperationID: r.OperationID, Refusal: refusal, Reason: err.Reason(), Remedy: err.Remedy()}
}

func (o *holdOwner) gitInspectionActive() bool {
	return len(o.children) > 0 && o.runtime.env("OBERTH_HOLD_SOURCE") == "1"
}

func (o *holdOwner) startHeldInspection(ctx context.Context, r holdRequest) (*inspection, holdFrame) {
	var checkpoint *assistpatch.GitCheckpoint
	var cleanup func(context.Context) error
	if o.runtime.env("OBERTH_HOLD_SOURCE") == "1" {
		if o.gitRestoreFailed {
			return nil, inspectionGitRefusal(r, model.HoldGitRestorationFailed)
		}
		ctx, cancel := context.WithTimeout(ctx, min(o.remainingLocked(), 30*time.Second))
		defer cancel()
		var err error
		checkpoint, err = assistpatch.CheckpointGit(ctx, o.sourceRoot())
		if err != nil {
			return nil, inspectionGitRefusal(r, model.HoldGitCheckpointFailed)
		}
		if o.runtime.inspectCleanup != nil {
			cleanup, err = o.runtime.inspectCleanup(ctx)
			if err != nil {
				checkpoint.Close()
				return nil, inspectionGitRefusal(r, model.HoldGitCheckpointFailed)
			}
		}
	}
	child, err := o.runtime.start(r.Argv, r.Stdin)
	if err != nil {
		if checkpoint != nil {
			checkpoint.Close()
		}
		return nil, holdFrame{Type: "start_failed", Generation: o.generation, OperationID: r.OperationID, Reason: "command could not start"}
	}
	child.git, child.cleanup = checkpoint, cleanup
	return child, holdFrame{}
}

func (o *holdOwner) finishInspection(ctx context.Context, child *inspection, frame holdFrame) holdFrame {
	pid := child.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = child.cmd.Process.Kill()
	o.mu.Lock()
	defer o.unlock()
	defer delete(o.children, pid)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	o.restoreInspectionGit(ctx, child, child.cleanup)
	if child.gitRefusal != "" {
		return inspectionGitRefusal(holdRequest{}, child.gitRefusal)
	}
	if frame.Type == "exit" && !o.closing {
		clock := o.statusFrame("")
		frame.OpenBy, frame.ClockReason = clock.OpenBy, clock.ClockReason
		frame.RemainingMS, frame.OpenedMS, frame.TTLPaused = clock.RemainingMS, clock.OpenedMS, clock.TTLPaused
	}
	return frame
}

// Both exec completion and capture hold o.mu. Capture has already quiesced
// the container, so it restores the outstanding checkpoint without a second sweep.
func (o *holdOwner) restoreInspectionGit(ctx context.Context, child *inspection, cleanup func(context.Context) error) {
	if child.git == nil {
		return
	}
	checkpoint := child.git
	defer checkpoint.Close()
	child.git = nil
	var changed bool
	var err error
	select {
	case <-child.done:
		changed, err = checkpoint.Restore(ctx, o.sourceRoot(), cleanup)
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		o.gitRestoreFailed, o.captureErr = true, err
		child.gitRefusal = model.HoldGitRestorationFailed
	} else if changed {
		child.gitRefusal = model.HoldGitChangesUndone
	}
}

func (o *holdOwner) restoreStoppedInspections(ctx context.Context) error {
	for _, child := range o.children {
		if child.git == nil {
			continue
		}
		o.restoreInspectionGit(ctx, child, nil)
	}
	if o.gitRestoreFailed {
		return model.HoldGitInspectionError(model.HoldGitRestorationFailed)
	}
	return nil
}
