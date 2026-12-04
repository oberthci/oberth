package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func issueBranch(v model.Issue) stateport.IssueBranch {
	ref := v.Branch
	if ref != "" && !strings.HasPrefix(ref, "refs/") {
		ref = "refs/heads/" + ref
	}
	return stateport.IssueBranch{Repo: v.Repo, Ref: ref, IssueID: v.ID}
}

// Delivery is optional evidence with a budget shared by the page and sidebar.
const issueDeliveryBudget = 250 * time.Millisecond

type issueDeliveryDeadline struct{}

func deliveryContext(ctx context.Context) (context.Context, context.CancelFunc) {
	if deadline, ok := ctx.Value(issueDeliveryDeadline{}).(time.Time); ok {
		return context.WithDeadline(ctx, deadline)
	}
	return context.WithTimeout(ctx, issueDeliveryBudget)
}

// Enrich visible branches with a separate floor for each issue.
func (s *Service) issueDeliveries(ctx context.Context, a actor.Actor, issues []model.Issue) error {
	branches := []stateport.IssueBranch{}
	seen := map[stateport.IssueBranch]bool{}
	for i, v := range issues {
		b := issueBranch(v)
		if b.Ref == "" || !a.CanTouchRepository(b.Repo) {
			continue
		}
		issues[i].Delivery = ""
		if !seen[b] {
			branches = append(branches, b)
			seen[b] = true
		}
	}
	if len(branches) == 0 {
		return nil
	}
	ctx, cancel := deliveryContext(ctx)
	defer cancel()
	delivery, err := s.c.People.Issues.IssueDeliveries(ctx, branches)
	if err != nil {
		return err
	}
	for i, v := range issues {
		if d := delivery[issueBranch(v)]; d != "" {
			issues[i].Delivery = d
		}
	}
	return nil
}

func (s *Service) issueActivity(ctx context.Context, a actor.Actor, v *model.Issue, window time.Duration) error {
	now := s.c.Now()
	b := issueBranch(*v)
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
