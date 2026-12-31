package fake

import (
	"context"
	"slices"
	"strings"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (f *Runs) RecordReview(ctx context.Context, a stateport.Action, v stepmodel.Review) error {
	return f.movingChange(ctx, "RecordReview", a.Events, func(m *runMemory) error {
		if v.IssueID != 0 && m.issues[v.IssueID].Repo != v.Repo {
			return runProblem(publicerr.NotFound)
		}
		if m.pushed(v.Repo, v.SHA, a.Actor, true) {
			return stateport.SelfReviewError()
		}
		m.reviews = append(m.reviews, v)
		m.record(a.Actor, "review.record", v.RunID, v.Verdict)
		return nil
	})
}

func (f *Runs) PushedCommit(ctx context.Context, repo, sha, who string) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.before(ctx, "PushedCommit", false); err != nil {
		return false, err
	}
	return f.data.pushed(repo, sha, who, true), nil
}

func (m *runMemory) pushed(repo, sha, who string, includeTags bool) bool {
	key := commitActor{repo, sha, who}
	if nonTag, found := m.pushers[key]; found && (includeTags || nonTag) {
		return true
	}
	for _, r := range m.runs {
		if r.CommitSHA == nil || r.Origin.RerunOf != "" {
			continue
		}
		if (commitActor{r.Repo, *r.CommitSHA, r.Origin.Actor}) == key && (includeTags || !strings.HasPrefix(r.Ref, "refs/tags/")) {
			return true
		}
	}
	return false
}

func (m *runMemory) approved(repo, sha string) bool {
	seen := map[string]bool{}
	for _, v := range slices.Backward(m.reviews) {
		if v.Repo != repo || v.SHA != sha || v.Reviewer == "" || seen[v.Reviewer] {
			continue
		}
		seen[v.Reviewer] = true
		if v.Verdict == "ok" && !m.pushed(repo, sha, v.Reviewer, true) {
			return true
		}
	}
	return false
}

func (f *Runs) Reviews(ctx context.Context, repo, sha string, issue int64) (stepmodel.ReviewPage, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var page stepmodel.ReviewPage
	if err := f.before(ctx, "Reviews", false); err != nil {
		return page, err
	}
	for _, v := range slices.Backward(f.data.reviews) {
		if v.Repo == repo && (issue > 0 && v.IssueID == issue || issue == 0 && v.SHA == sha) {
			if len(page.Reviews) == stepmodel.ReviewLimit {
				page.MoreReviews = true
				break
			}
			page.Reviews = append(page.Reviews, v)
		}
	}
	return page, nil
}
