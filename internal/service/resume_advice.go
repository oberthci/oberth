package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) pushResumeAdvice(ctx context.Context, a actor.Actor, r stateport.Run) bool {
	if r.Failure != nil && r.Failure.Class == stepmodel.FailureInfrastructure {
		return false
	}
	if !pushResumable(a, r, s.c.Now()) || !s.pushAllowed(ctx, a, r) {
		return false
	}
	if checkResumeBranch(r, func() (string, error) { return s.adviceDefaultBranch(ctx, r.Repo) }) != nil {
		return false
	}
	return s.adviceLatestRun(ctx, r.Repo, r.Ref) == r.ID
}

// Latest selection is independent of page cursors/status and includes assisted
// successors. Both successful reads and failures belong to this read's frame.
func (s *Service) adviceLatestRun(ctx context.Context, repo, ref string) string {
	frame := ctx.Value(nextReadKey{}).(*nextRead)
	frame.mu.Lock()
	defer frame.mu.Unlock()
	if frame.latest == nil {
		frame.latest = make(map[nextRefKey]string)
	}
	key := nextRefKey{repo, ref}
	if id, ok := frame.latest[key]; ok {
		return id
	}
	latest, _ := s.latestBranchRun(ctx, repo, ref)
	frame.latest[key] = latest.ID
	return latest.ID
}

// latestBranchRun uses the push-resume selection scope, including assisted runs.
func (s *Service) latestBranchRun(ctx context.Context, repo, ref string) (stateport.Run, error) {
	rows, err := s.c.Runs.Runs(ctx, stateport.RunFilter{Repositories: []string{repo}, Ref: ref, Limit: 1})
	if err != nil {
		return stateport.Run{}, err
	}
	if len(rows) == 0 {
		return stateport.Run{}, nil
	}
	return rows[0], nil
}

func newerRun(id, latest string) string {
	if latest != id {
		return latest
	}
	return ""
}
