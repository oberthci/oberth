package service

import (
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

const (
	reasonRepoIdentity = "SSH identity refused."
	reasonRepoEmpty    = "no branches synced"
	reasonRepoFailed   = "default branch failed"
	reasonRepoUnknown  = "default branch unknown"
	reasonRepoNoRun    = "no default branch run"
	reasonRepoIdle     = "default branch idle 7d"
)

// setRepositoryReasons is shared by the list and the notice opened by its row.
// A branch name belongs in its own cell, never in the bounded reason.
func setRepositoryReasons(repos []apicontract.Repository, now time.Time) {
	for i := range repos {
		repo := &repos[i]
		switch {
		case repo.SSHIdentity != nil && repo.SSHIdentity.DisplayReason != "":
			repo.DisplayReason = reasonRepoIdentity
		case repo.BranchCount != nil && *repo.BranchCount == 0:
			repo.DisplayReason = reasonRepoEmpty
		case repo.LatestRun != nil && repo.LatestRun.Status == stepmodel.RunFailed:
			repo.DisplayReason = reasonRepoFailed
		case repo.DefaultBranch == "":
			repo.DisplayReason = reasonRepoUnknown
		case repo.LatestRun == nil:
			repo.DisplayReason = reasonRepoNoRun
		case now.Sub(repo.LatestRun.CreatedAt) >= 7*24*time.Hour:
			repo.DisplayReason = reasonRepoIdle
		default:
			repo.DisplayReason = ""
		}
	}
}
