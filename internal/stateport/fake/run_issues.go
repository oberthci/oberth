package fake

import (
	"context"
	"slices"
	"sort"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

type runIssueMentions struct {
	ids  []int64
	more bool
}

func (m *runMemory) mentionedIssues(repo string, ids []int64) runIssueMentions {
	var found []int64
	for _, id := range ids {
		if issue, ok := m.issues[id]; ok && issue.Repo == repo {
			found = append(found, id)
		}
	}
	slices.Sort(found)
	found = slices.Compact(found)
	return runIssueMentions{ids: found[:min(len(found), model.MaxCommitIssues)], more: len(found) > model.MaxCommitIssues}
}

func (m *runMemory) recordRunMentions(run stateport.Run, a stateport.Acceptance) {
	if !run.HasAdmission {
		return
	}
	var mentions runIssueMentions
	switch {
	case a.PromotionID != "":
		p := m.promotions[a.PromotionID]
		mentions = runIssueMentions{ids: p.MentionedIssueIDs, more: p.MoreMentionedIssues}
	case len(a.Request.CommitIssueIDs) != 0:
		mentions = m.mentionedIssues(run.Repo, a.Request.CommitIssueIDs)
	case a.Resume != nil:
		mentions = m.runMentions[run.Origin.ResumedFrom]
	default:
		mentions = m.runMentions[a.RerunOf]
	}
	if len(mentions.ids) != 0 {
		m.runMentions[run.ID] = mentions
	}
}

func (f *Runs) RunIssuesForRun(ctx context.Context, scope stateport.IssueScope, branch stateport.IssueBranch, runID string) ([]model.Issue, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "RunIssuesForRun", false); err != nil {
		return nil, false, err
	}
	out := f.data.runIssueLinks(scope, branch)
	mentions := f.data.runMentions[runID]
	if run, ok := f.data.runs[runID]; ok && run.Repo == branch.Repo {
		for _, id := range mentions.ids {
			issue, ok := f.data.issues[id]
			if ok && issue.Repo == branch.Repo && issueInScope(issue, scope) && !slices.ContainsFunc(out, func(v model.Issue) bool { return v.ID == id }) {
				out = append(out, runIssueLink(issue))
			}
		}
		sortRunIssues(out)
	}
	return out, len(out) != 0 && mentions.more, nil
}

func (m *runMemory) runIssueLinks(scope stateport.IssueScope, branch stateport.IssueBranch) []model.Issue {
	out := []model.Issue{}
	if branch.Ref != "" {
		for _, issue := range m.issues {
			if issueInScope(issue, scope) && issue.State == model.IssueOpen && issue.Repo == branch.Repo && issue.Branch == branch.Ref {
				out = append(out, runIssueLink(issue))
			}
		}
	}
	sortRunIssues(out)
	return out[:min(len(out), 50)]
}

func runIssueLink(issue model.Issue) model.Issue {
	return model.Issue{ID: issue.ID, Title: issue.Title, ShortTitle: issue.ShortTitle}
}

func sortRunIssues(issues []model.Issue) {
	sort.Slice(issues, func(i, j int) bool { return issues[i].ID > issues[j].ID })
}
