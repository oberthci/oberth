package argojob

import (
	"context"
	"syscall"
	"time"

	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

const (
	gitWriteReason       = "Git writes are disabled in holds"
	gitWriteRemedy       = "Edit files here and commit outside the hold."
	gitInspectionBusy    = "hold_git_inspection_active"
	gitCheckpointFailed  = "hold_git_checkpoint_failed"
	gitChangesUndone     = "hold_git_changes_undone"
	gitRestorationFailed = "hold_git_restoration_failed"
)

func inspectionGitError(refusal string) *publicerr.Error {
	var err *publicerr.Error
	switch refusal {
	case gitInspectionBusy:
		err = publicerr.New(publicerr.Conflict, "source inspection is still running", "Wait for the inspection to finish, then try again.", nil)
	case gitCheckpointFailed:
		err = publicerr.New(publicerr.InvalidTransition, "Git metadata could not be protected", model.HoldAbandonRemedy, nil)
	case gitChangesUndone:
		err = publicerr.New(publicerr.InvalidTransition, "Git metadata changes were undone", gitWriteRemedy, nil)
	case gitRestorationFailed:
		err = publicerr.New(publicerr.InvalidTransition, "Git metadata could not be restored", model.HoldAbandonRemedy, nil)
	default:
		return nil
	}
	err.ID = refusal
	return err
}

func inspectionGitRefusal(r holdRequest, refusal string) holdFrame {
	err := inspectionGitError(refusal)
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
			return nil, inspectionGitRefusal(r, gitRestorationFailed)
		}
		ctx, cancel := context.WithTimeout(ctx, min(o.remainingLocked(), 30*time.Second))
		defer cancel()
		var err error
		checkpoint, err = assistpatch.CheckpointGit(ctx, o.sourceRoot())
		if err != nil {
			return nil, inspectionGitRefusal(r, gitCheckpointFailed)
		}
		if o.runtime.inspectCleanup != nil {
			cleanup, err = o.runtime.inspectCleanup(ctx)
			if err != nil {
				checkpoint.Close()
				return nil, inspectionGitRefusal(r, gitCheckpointFailed)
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
	o.mu.Lock()
	defer o.unlock()
	defer delete(o.children, pid)
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	o.restoreInspectionGit(ctx, child, child.cleanup)
	if child.gitRefusal != "" {
		return inspectionGitRefusal(holdRequest{}, child.gitRefusal)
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
		child.gitRefusal = gitRestorationFailed
	} else if changed {
		child.gitRefusal = gitChangesUndone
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
		return inspectionGitError(gitRestorationFailed)
	}
	return nil
}
