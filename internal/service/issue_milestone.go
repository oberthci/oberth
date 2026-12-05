package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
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
	branch, err := issueBranchInput(q.Branch)
	if err != nil {
		return model.Issue{}, err
	}
	v := model.Issue{Kind: kind, Title: q.Title, Body: *q.Body, Upstream: q.Upstream, Branch: branch}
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
	p := model.IssuePatch{Labels: q.Labels, Milestone: q.Milestone, Due: q.Due}
	return p.ApplyWorkspace(v)
}

func (s *Service) workspaceUpstream(ctx context.Context, a actor.Actor, issue model.Issue) (string, error) {
	if issue.Kind == model.IssueMilestone && issue.Upstream == "global" {
		return "global", workspaceScope(a, issue.Kind, issue.Upstream)
	}
	return s.issueUpstream(ctx, a, issue.Upstream)
}

func issueBranchInput(branch string) (string, error) {
	if branch == "" {
		return "", nil
	}
	if !strings.HasPrefix(branch, "refs/") {
		branch = "refs/heads/" + branch
	}
	if gitport.ValidateBranch(branch) != nil {
		return "", bad("branch")
	}
	return branch, nil
}

func (s *Service) issueCodePatch(ctx context.Context, a actor.Actor, issue model.Issue, q apicontract.IssueUpdateArgs) (apicontract.IssueUpdateArgs, error) {
	if q.Branch != nil && *q.Branch != "" && q.Repo == nil {
		q.Repo = new(issue.Repo)
	}
	if q.Repo != nil && *q.Repo != "" {
		repo, err := s.resolveRepo(ctx, a, *q.Repo)
		if err != nil {
			return q, err
		}
		q.Repo = new(repo.Canonical)
		upstream, _, _ := strings.Cut(repo.Canonical, "/")
		wanted := issue.Upstream
		if q.Upstream != nil {
			wanted = *q.Upstream
		}
		if upstream != wanted {
			return q, bad("upstream")
		}
	}
	if q.Branch != nil {
		branch, err := issueBranchInput(*q.Branch)
		if err != nil {
			return q, err
		}
		q.Branch = &branch
	}
	return q, nil
}
