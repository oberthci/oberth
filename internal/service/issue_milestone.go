package service

import (
	"context"
	"strings"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitport"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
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
	if err := validateOwner(q.Owner); err != nil {
		return model.Issue{}, err
	}
	v := model.Issue{VerifyLive: q.VerifyLive, Kind: kind, Title: q.Title, ShortTitle: q.ShortTitle, Body: *q.Body, Upstream: q.Upstream, Branch: q.Branch}
	if q.Repo != "" {
		repo, err := s.resolveRepo(ctx, a, q.Repo)
		if err != nil {
			return v, err
		}
		v.Repo = repo.Canonical
		if v.Upstream == "" {
			v.Upstream, _, _ = strings.Cut(repo.Canonical, "/")
		}
	}
	p := model.IssuePatch{Owner: &q.Owner, Priority: issuePriority(q.Priority), Labels: q.Labels, Milestones: q.Milestones, Due: q.Due}
	v, err := p.ApplyWorkspace(v)
	if err == nil {
		err = validateIssueBranch(v)
	}
	return v, err
}

func (s *Service) workspaceUpstream(ctx context.Context, a actor.Actor, issue model.Issue) (string, error) {
	if issue.Kind == model.IssueMilestone && issue.Upstream == "global" {
		return "global", workspaceScope(a, issue.Kind, issue.Upstream)
	}
	return s.issueUpstream(ctx, a, issue.Upstream)
}

func validateOwner(owner string) error {
	if owner != "" && publicIdentity(owner, nil) != nil {
		return bad("owner")
	}
	return nil
}

func issueUpdatePatch(q apicontract.IssueUpdateArgs) (model.IssuePatch, error) {
	if q.Owner != nil {
		if err := validateOwner(*q.Owner); err != nil {
			return model.IssuePatch{}, err
		}
	}
	p := model.IssuePatch{
		VerifyLive: q.VerifyLive, ID: q.ID, ExpectedRevision: q.ExpectedRevision,
		Title: q.Title, ShortTitle: q.ShortTitle, Body: q.Body, Upstream: q.Upstream,
		Priority: issuePriority(q.Priority), Repo: q.Repo, Branch: q.Branch, Labels: q.Labels,
		Owner: q.Owner, Milestones: q.Milestones, AddMilestones: q.AddMilestones, RemoveMilestones: q.RemoveMilestones, Due: q.Due,
	}
	if q.ExpectedBodySHA256 != nil {
		if *q.ExpectedBodySHA256 == "" {
			return model.IssuePatch{}, bad("expected_body_sha256")
		}
		p.ExpectedBodySHA256 = *q.ExpectedBodySHA256
	}
	return p.Clone(), nil
}

func (s *Service) issueCodePatch(ctx context.Context, a actor.Actor, issue model.Issue, q apicontract.IssueUpdateArgs) (apicontract.IssueUpdateArgs, error) {
	q, err := s.issueCodeRepository(ctx, a, issue, q)
	if err != nil {
		return q, err
	}
	v, err := (model.IssuePatch{Repo: q.Repo, Branch: q.Branch, Upstream: q.Upstream}).ApplyWorkspace(issue)
	if err == nil {
		err = validateIssueBranch(v)
	}
	if q.Branch != nil {
		q.Branch = &v.Branch
	}
	return q, err
}

// issueCodeRepository resolves the repository that a manual issue's code edit
// names or keeps, so only an authorized canonical name is stored. The model
// refuses other kinds before any caller-supplied code resolves.
func (s *Service) issueCodeRepository(ctx context.Context, a actor.Actor, issue model.Issue, q apicontract.IssueUpdateArgs) (apicontract.IssueUpdateArgs, error) {
	if issue.Kind != model.IssueManual || q.Repo == nil && q.Branch == nil {
		return q, nil
	}
	name := issue.Repo
	if q.Repo != nil {
		name = *q.Repo
	}
	if name == "" {
		return q, nil
	}
	repo, err := s.resolveRepo(ctx, a, name)
	if err == nil && q.Repo != nil {
		q.Repo = &repo.Canonical
	}
	return q, err
}

func validateIssueBranch(v model.Issue) error {
	if v.Branch == "" || gitport.ValidateBranch(v.Branch) == nil {
		return nil
	}
	problem := publicerr.Classify(bad("branch"))
	problem.Detail = v.CodeNext()
	return problem
}

// Resolve at execution, after code-link authorization. Missing Git evidence
// still permits the association, but cannot accept an earlier release.
func (s *Service) issueLinkHead(ctx context.Context, issue model.Issue, patch model.IssuePatch) *stateport.ReceivedRef {
	if patch.Repo == nil && patch.Branch == nil {
		return nil
	}
	linked, err := patch.ApplyWorkspace(issue)
	observed := &stateport.ReceivedRef{Repo: linked.Repo, Ref: linked.Branch}
	if err != nil || linked.Kind != model.IssueManual || linked.State != model.IssueOpen || linked.Repo == "" || linked.Branch == "" {
		return observed
	}
	ref, err := s.c.Git.ResolveRef(ctx, linked.Repo, linked.Branch)
	if err == nil && ref.CommitSHA == ref.ObjectSHA {
		observed.ObjectSHA = ref.CommitSHA
	}
	return observed
}

func (s *Service) issueMilestoneSummary(ctx context.Context, a actor.Actor, id *int64) (*model.IssueMilestoneSummary, error) {
	if id == nil {
		return nil, nil
	}
	page, err := s.c.People.Issues.ScopedIssues(ctx, issueReadScope(a), model.IssueFilter{Workspace: true, State: "all", WorkspaceMilestone: *id, Milestone: *id, Limit: 1})
	if err != nil {
		return nil, err
	}
	if page.Workspace == nil {
		return nil, nil
	}
	for _, m := range page.Workspace.Milestones {
		if m.ID == *id {
			return &model.IssueMilestoneSummary{ID: m.ID, Title: m.Title, ShortTitle: m.ShortTitle, Counts: m.Counts}, nil
		}
	}
	return nil, nil
}

func (s *Service) observeIssueMilestone(ctx context.Context, a actor.Actor, v *model.Issue) {
	var id *int64
	if len(v.Milestones) == 1 {
		id = &v.Milestones[0]
	}
	if v.Kind == model.IssueMilestone {
		id = &v.ID
	}
	summary, err := s.issueMilestoneSummary(ctx, a, id)
	if err != nil {
		v.MilestoneSummaryReason = "Milestone progress unavailable"
		return
	}
	v.MilestoneSummary = summary
}

func issuePriority(value *string) *model.IssuePriority {
	if value == nil {
		return nil
	}
	return new(model.IssuePriority(*value))
}

func fillMilestoneList(out *apicontract.IssuePage, page stateport.IssuePage) {
	workspace := page.Workspace
	if workspace == nil {
		return
	}
	rows := make([]apicontract.IssueMilestoneRow, 0, len(workspace.Milestones))
	for _, m := range workspace.Milestones {
		row := apicontract.IssueMilestoneRow{ID: m.ID, Title: m.Title, ShortTitle: m.ShortTitle, State: m.State, Due: m.Due,
			IssueMilestoneCount: page.MilestoneCounts[m.ID]}
		if len(m.Milestones) != 0 {
			row.Parent = new(m.Milestones[0])
		}
		rows = append(rows, row)
	}
	out.Milestones = &rows
	out.MilestonesOffset, out.MilestonesTotal = &workspace.Offset, &workspace.Total
	out.MilestoneNextBefore, out.MilestoneNextAfter = workspace.Before, workspace.After
	out.UnassignedCount = new(page.MilestoneCounts[0].Count)
}
