package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) pushResumeAdvice(ctx context.Context, a actor.Actor, r stateport.Run) bool {
	if !resumableBranch(r) || !r.HasAdmission || r.Origin.NativeUID() == "" || r.Failed == 0 || resumePolicy(a, r) != nil {
		return false
	}
	if checkResumeBranch(r, func() (string, error) {
		return s.adviceDefaultBranch(ctx, r.Repo)
	}) != nil {
		return false
	}
	// Like pushResume, include assisted successors and ignore the view's
	// history cursor and status filters when selecting the branch's latest run.
	rows, err := s.c.Runs.Runs(ctx, stateport.RunFilter{Repositories: []string{r.Repo}, Ref: r.Ref, Limit: 1})
	return err == nil && len(rows) == 1 && rows[0].ID == r.ID
}
