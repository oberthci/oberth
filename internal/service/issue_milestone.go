package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func issueCreateScope(a actor.Actor, q apicontract.IssueCreateArgs) error {
	if q.Upstream == "" {
		return nil
	}
	return workspaceScope(a, model.IssueKind(q.Kind), q.Upstream)
}

func workspaceScope(a actor.Actor, kind model.IssueKind, upstream string) error {
	if kind == model.IssueMilestone && upstream == "global" {
		if !a.Admin || len(a.Scope) != 0 {
			return refuse(installation)
		}
		return nil
	}
	return issueScope(a, upstream)
}

func (s *Service) newWorkspaceIssue(ctx context.Context, a actor.Actor, q apicontract.IssueCreateArgs) (model.Issue, error) {
	kind := model.IssueKind(q.Kind)
	if kind == "" {
		kind = model.IssueManual
	}
	if kind != model.IssueManual && kind != model.IssueMilestone {
		return model.Issue{}, bad("kind")
	}
	v := model.Issue{Kind: kind, Title: q.Title, Body: *q.Body, Upstream: q.Upstream}
	if q.Repo != "" {
		repo, err := s.resolveRepo(ctx, a, q.Repo)
		if err != nil {
			return v, err
		}
		upstream, _, _ := strings.Cut(repo.Canonical, "/")
		if q.Upstream != "" && q.Upstream != upstream {
			return v, bad("upstream")
		}
		v.Repo, v.Upstream = repo.Canonical, upstream
	}
	p := model.IssuePatch{Labels: q.Labels, AddLabels: q.AddLabels, RemoveLabels: q.RemoveLabels, Milestone: q.Milestone, Due: q.Due}
	return p.ApplyWorkspace(v)
}

func (s *Service) workspaceUpstream(ctx context.Context, a actor.Actor, issue model.Issue) (string, error) {
	if issue.Kind == model.IssueMilestone && issue.Upstream == "global" {
		return "global", workspaceScope(a, issue.Kind, issue.Upstream)
	}
	return s.issueUpstream(ctx, a, issue.Upstream)
}
