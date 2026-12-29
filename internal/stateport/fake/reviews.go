package fake

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (f *Runs) RecordReview(ctx context.Context, a stateport.Action, v stepmodel.Review) error {
	return f.movingChange(ctx, "RecordReview", a.Events, func(m *runMemory) error {
		if v.IssueID != 0 && m.issues[v.IssueID].Repo != v.Repo {
			return runProblem(publicerr.NotFound)
		}
		for _, r := range m.runs {
			if r.Repo == v.Repo && r.CommitSHA != nil && *r.CommitSHA == v.SHA && r.Origin.Actor == a.Actor && r.Origin.RerunOf == "" {
				return stateport.SelfReviewError()
			}
		}
		m.reviews = append(m.reviews, v)
		m.record(a.Actor, "review.record", v.RunID, v.Verdict)
		return nil
	})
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
