package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) PrepareReviewRecord(ctx context.Context, c apicontract.Caller, q apicontract.ReviewRecordArgs) (apicontract.Call[stepmodel.Review], error) {
	a, err := s.allow(ctx, c.Actor, "review_record")
	if err != nil {
		return nil, err
	}
	q.Text = strings.TrimSpace(q.Text)
	r, err := s.reviewRun(ctx, a, q)
	if err != nil {
		return nil, err
	}
	v := stepmodel.Review{Repo: r.Repo, SHA: q.SHA, RunID: r.ID, Reviewer: a.Identity, Verdict: q.Verdict, Text: q.Text}
	if q.IssueID != nil {
		v.IssueID = *q.IssueID
	}
	author, err := s.originalPush(ctx, r)
	if err != nil {
		return nil, err
	}
	return bounded(func(ctx context.Context) (stepmodel.Review, error) {
		current, err := s.allow(ctx, a, "review_record")
		if err != nil {
			return stepmodel.Review{}, err
		}
		if !sameReadAuthority(a, current) {
			return stepmodel.Review{}, refuse(forbidden)
		}
		event := s.event(author, model.EventReviewRecorded, "Review recorded", s.c.NewID())
		v.RecordedAt = event.Event.At.UTC()
		err = s.c.Runs.RecordReview(ctx, stateport.Action{Actor: a.Identity, Events: []stateport.EventWrite{event}}, v)
		return v, err
	}), nil
}

func (s *Service) reviewRun(ctx context.Context, a actor.Actor, q apicontract.ReviewRecordArgs) (stateport.Run, error) {
	if q.Repo == "" || q.RunID == "" {
		return stateport.Run{}, bad("repo/run_id")
	}
	if q.Verdict != "ok" && q.Verdict != "changes" {
		return stateport.Run{}, bad("verdict")
	}
	if q.Text == "" || utf8.RuneCountInString(q.Text) > 240 {
		return stateport.Run{}, bad("text")
	}
	r, err := s.resolveRun(ctx, a, runQuery{Repo: q.Repo, ID: q.RunID, View: true})
	if err != nil {
		return stateport.Run{}, err
	}
	if r.ID != q.RunID || r.CommitSHA == nil || *r.CommitSHA != q.SHA {
		return stateport.Run{}, bad("run_id/sha")
	}
	return r, nil
}

// A reproduction belongs to its requester. Notify the original push.
func (s *Service) originalPush(ctx context.Context, r stateport.Run) (stateport.Run, error) {
	for r.Origin.RerunOf != "" {
		parent, e := s.c.Runs.Run(ctx, r.Origin.RerunOf)
		if e != nil {
			return stateport.Run{}, e
		}
		if parent.Repo != r.Repo || parent.CommitSHA == nil || *parent.CommitSHA != *r.CommitSHA || parent.Sequence >= r.Sequence {
			return stateport.Run{}, bad("run_id")
		}
		r = parent
	}
	return r, nil
}

func (s *Service) runReviews(ctx context.Context, view *stepmodel.RunSummary) error {
	if view.CommitSHA == nil {
		return nil
	}
	var err error
	view.ReviewPage, err = s.c.Runs.Reviews(ctx, view.Repo, *view.CommitSHA, 0)
	return err
}
