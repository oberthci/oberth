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

// lastRunAt is when the repository last ran on any branch or tag: a default
// branch moved by promotion is not idle while other branches run.
func lastRunAt(repo apicontract.Repository) time.Time {
	at := repo.LatestRun.CreatedAt
	if n := len(repo.RecentRuns); n > 0 && repo.RecentRuns[n-1].CreatedAt.After(at) {
		at = repo.RecentRuns[n-1].CreatedAt
	}
	return at
}

// setRepositoryReasons is shared by the list and the notice opened by its row.
// A branch name belongs in its own cell, never in the bounded reason. A list not
// asked for the strip read only each newest run, for the idle reason, and sends none.
func setRepositoryReasons(repos []apicontract.Repository, now time.Time, strips bool) {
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
		case now.Sub(lastRunAt(*repo)) >= 7*24*time.Hour:
			repo.DisplayReason = reasonRepoIdle
		default:
			repo.DisplayReason = ""
		}
		if !strips {
			repo.RecentRuns = nil
		}
	}
}
