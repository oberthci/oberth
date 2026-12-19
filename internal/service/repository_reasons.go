package service

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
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

// setRepositoryReasons returns possible idle rows for a single activity check.
// Drop the newest mark after using it if the caller did not request history.
func setRepositoryReasons(repos []apicontract.Repository, now time.Time, strips bool) map[string]*apicontract.Repository {
	idle := map[string]*apicontract.Repository{}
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
			idle[repo.Repo] = repo
		default:
			repo.DisplayReason = ""
		}
		if !strips {
			repo.RecentRuns = nil
		}
	}
	return idle
}

// An active run can be older than seven days and outside the history strip.
// Check only the idle candidates, in one read for the page.
func (s *Service) withRepositoryReasons(ctx context.Context, repos []apicontract.Repository, strips bool) ([]apicontract.Repository, error) {
	idle := setRepositoryReasons(repos, s.c.Now(), strips)
	if len(idle) == 0 {
		return repos, nil
	}
	groups, err := s.c.Runs.RunCountGroups(ctx, stateport.RunFilter{Repositories: slices.Collect(maps.Keys(idle)), Active: true})
	if err != nil {
		return nil, err
	}
	for _, group := range groups {
		idle[group.Repo].DisplayReason = ""
	}
	return repos, nil
}
