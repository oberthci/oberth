package model

import "github.com/oberthci/oberth/internal/publicerr"

const (
	HoldGitWriteRemedy       = "Edit files here and commit outside the hold."
	HoldGitInspectionActive  = "hold_git_inspection_active"
	HoldGitCheckpointFailed  = "hold_git_checkpoint_failed"
	HoldGitChangesUndone     = "hold_git_changes_undone"
	HoldGitRestorationFailed = "hold_git_restoration_failed"
)

// HoldGitInspectionError resolves a Git inspection refusal by its protocol ID.
func HoldGitInspectionError(refusal string) *publicerr.Error {
	var err *publicerr.Error
	switch refusal {
	case HoldGitInspectionActive:
		err = publicerr.New(publicerr.Conflict, "source inspection is still running", "Wait for the inspection to finish, then try again.", nil)
	case HoldGitCheckpointFailed:
		err = publicerr.New(publicerr.InvalidTransition, "Git metadata could not be protected", HoldAbandonRemedy, nil)
	case HoldGitChangesUndone:
		err = publicerr.New(publicerr.InvalidTransition, "Git metadata changes were undone", HoldGitWriteRemedy, nil)
	case HoldGitRestorationFailed:
		err = publicerr.New(publicerr.InvalidTransition, "Git metadata could not be restored", HoldAbandonRemedy, nil)
	default:
		return nil
	}
	err.ID = refusal
	return err
}
