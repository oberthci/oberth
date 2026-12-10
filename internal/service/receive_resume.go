package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// pushResume runs after the receive moves the ref. Unlike selection for
// evidence, the latest branch run includes assisted successors.
func (s *Service) pushResume(ctx context.Context, q model.CIRequest) (*stateport.Run, string) {
	if !strings.HasPrefix(q.Ref, "refs/heads/") {
		return nil, "branch required; full run"
	}
	branch, err := s.c.Source.DefaultBranch(ctx, q.Repo)
	if err != nil {
		return nil, "resume unavailable; full run"
	}
	if branch == q.Ref {
		return nil, "default branch; full run"
	}
	rows, err := s.c.Runs.Runs(ctx, stateport.RunFilter{Repositories: []string{q.Repo}, Ref: q.Ref, Limit: 1})
	if err != nil {
		return nil, "resume unavailable; full run"
	}
	if len(rows) == 0 || rows[0].Status != stepmodel.RunFailed {
		return nil, "no failed latest run; full run"
	}
	r, err := s.c.Runs.Run(ctx, rows[0].ID)
	if err != nil {
		return nil, "resume unavailable; full run"
	}
	if !resumableBranch(r) || resumePolicy(q.Actor, r) != nil {
		return nil, "run cannot resume; full run"
	}
	if s.resumeHead(ctx, r, *q.CommitSHA) != nil {
		return nil, "fix cannot resume; full run"
	}
	return &r, ""
}
