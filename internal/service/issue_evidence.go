package service

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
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

// Delivery is observed from receipts, never assigned as a work status.
func issueDeliveryRefusal(a actor.Actor, v model.Issue, wanted *string) error {
	if wanted == nil || (*wanted != "landed" && *wanted != "released") {
		return nil
	}
	reason := "Delivery is read-only."
	detail := fmt.Sprintf("Next: issue_get {\"id\":%d}; delivery comes from promotion and release receipts.", v.ID)
	if v.Branch == "" || v.Repo == "" {
		reason = "Issue branch is missing."
		detail = fmt.Sprintf("Next: issue_update {\"id\":%d,\"expected_revision\":%d,\"repo\":\"<repository>\",\"branch\":\"<branch>\"}; then push branch CI.", v.ID, v.Revision)
	} else if a.CanTouchRepository(v.Repo) {
		if v.Delivery == "unknown" {
			reason = "Delivery evidence is incomplete."
		} else if *wanted == "released" && v.Delivery != "released" {
			reason = "Release is not yet published."
			detail = fmt.Sprintf("Next: publication_list {\"repo\":%q}; confirm the release tag receipt before reading issue_get again.", v.Repo)
		}
	}
	problem := publicerr.New(publicerr.InvalidTransition, reason, "Keep work_status as todo, active, waiting or review; observe delivery separately.", nil)
	problem.Detail = detail
	return problem
}
