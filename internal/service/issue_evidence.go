package service

import (
	"context"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) issueActivity(ctx context.Context, a actor.Actor, v *model.Issue, window time.Duration) error {
	now := s.c.Now()
	b := stateport.IssueBranch{Repo: v.Repo, Ref: v.Branch, IssueID: v.ID}
	since := now.Add(-window)
	if b.Ref != "" && a.CanTouchRepository(b.Repo) {
		rows, err := s.c.People.Issues.IssueActivity(ctx, stateport.IssueActivityQuery{IssueBranch: b, Since: since, Until: now})
		if err != nil {
			return err
		}
		v.Activity = rows
	}
	if presence := apicontract.Presence(ctx); presence != nil && v.Lock != nil {
		if row := presence.LastCall(a, v.Lock.Owner, v.Repo, now); row != nil && !row.Time.Before(since) && !row.Time.After(now) {
			v.Activity = append(v.Activity, *row)
		}
	}
	slices.SortStableFunc(v.Activity, func(a, b model.IssueActivity) int { return b.Time.Compare(a.Time) })
	v.Activity = v.Activity[:min(50, len(v.Activity))]
	return nil
}
