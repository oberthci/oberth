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
	switch refusal {
	case gitInspectionBusy:
		return publicerr.New(publicerr.Conflict, "source inspection is still running", "Wait for the inspection to finish, then try again.", nil)
	case gitCheckpointFailed:
		return publicerr.New(publicerr.InvalidTransition, "Git metadata could not be protected", model.HoldAbandonRemedy, nil)
	case gitChangesUndone:
		return publicerr.New(publicerr.InvalidTransition, "Git metadata changes were undone", gitWriteRemedy, nil)
	case gitRestorationFailed:
		return publicerr.New(publicerr.InvalidTransition, "Git metadata could not be restored", model.HoldAbandonRemedy, nil)
	}
	return nil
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
	}
	child, err := o.runtime.start(r.Argv, r.Stdin)
	if err != nil {
		if checkpoint != nil {
			checkpoint.Close()
		}
		return nil, holdFrame{Type: "start_failed", Generation: o.generation, OperationID: r.OperationID, Reason: "command could not start"}
	}
	child.git = checkpoint
	return child, holdFrame{}
}

func (o *holdOwner) finishInspection(ctx context.Context, child *inspection, frame holdFrame) holdFrame {
	pid := child.cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	o.mu.Lock()
	defer o.unlock()
	defer delete(o.children, pid)
	if child.git == nil {
		return frame
	}
	defer child.git.Close()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	changed, err := o.restoreInspectionGit(ctx, child.git)
	if err != nil {
		o.gitRestoreFailed, o.captureErr = true, err
		return inspectionGitRefusal(holdRequest{}, gitRestorationFailed)
	}
	if changed {
		return inspectionGitRefusal(holdRequest{}, gitChangesUndone)
	}
	return frame
}

func (o *holdOwner) restoreInspectionGit(ctx context.Context, checkpoint *assistpatch.GitCheckpoint) (bool, error) {
	if o.runtime.quiesceInspect != nil {
		if err := o.runtime.quiesceInspect(ctx); err != nil {
			return false, err
		}
	}
	return checkpoint.Restore(ctx, o.sourceRoot())
}
