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
	v := model.Issue{Kind: kind, Title: q.Title, Body: *q.Body, Upstream: q.Upstream, Branch: q.Branch}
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
	v, err := p.ApplyWorkspace(v)
	if err == nil {
		err = validateIssueBranch(v.Branch)
	}
	return v, err
}

func (s *Service) workspaceUpstream(ctx context.Context, a actor.Actor, issue model.Issue) (string, error) {
	if issue.Kind == model.IssueMilestone && issue.Upstream == "global" {
		return "global", workspaceScope(a, issue.Kind, issue.Upstream)
	}
	return s.issueUpstream(ctx, a, issue.Upstream)
}

func (s *Service) issueCodePatch(ctx context.Context, a actor.Actor, issue model.Issue, q apicontract.IssueUpdateArgs) (apicontract.IssueUpdateArgs, error) {
	if q.WorkStatus != nil && (*q.WorkStatus == "landed" || *q.WorkStatus == "released") {
		rows := []model.Issue{issue}
		s.observeDelivery(ctx, a, rows)
		return q, issueDeliveryRefusal(a, rows[0], *q.WorkStatus)
	}
	// Apply the model's kind rule before resolving any caller-supplied code.
	v, err := (model.IssuePatch{Repo: q.Repo, Branch: q.Branch}).ApplyWorkspace(issue)
	if err != nil {
		return q, err
	}
	if (q.Repo != nil || q.Branch != nil || q.Upstream != nil) && v.Repo != "" {
		wanted := issue.Upstream
		if q.Upstream != nil {
			wanted = *q.Upstream
		}
		repo, err := s.issueCodeRepository(ctx, a, v.Repo, wanted)
		if err != nil {
			return q, err
		}
		if q.Repo != nil {
			q.Repo = &repo
		}

	}
	if q.Branch != nil {
		if err := validateIssueBranch(v.Branch); err != nil {
			return q, err
		}
		q.Branch = &v.Branch
	}
	return q, nil
}

func (s *Service) issueCodeRepository(ctx context.Context, a actor.Actor, name, wanted string) (string, error) {
	repo, err := s.resolveRepo(ctx, a, name)
	if err != nil {
		return "", err
	}
	upstream, _, _ := strings.Cut(repo.Canonical, "/")
	if upstream != wanted {
		return "", bad("upstream")
	}
	return repo.Canonical, nil
}

func validateIssueBranch(branch string) error {
	if branch != "" && gitport.ValidateBranch(branch) != nil {
		return bad("branch")
	}
	return nil
}
