package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// The sidebar describes the authorized workspace, independent of the current
// search and cursor. Member totals include descendants but not milestone records.
func (s *Service) issueWorkspace(ctx context.Context, a actor.Actor, scope stateport.IssueScope, windows model.IssueWindows) (*apicontract.IssueWorkspace, error) {
	out := &apicontract.IssueWorkspace{Milestones: []apicontract.IssueMilestone{}}
	members := model.IssueFilter{State: "all", Limit: 1, Windows: windows}
	page, err := s.issueDeliveryPage(ctx, a, scope, members)
	if err != nil {
		return nil, err
	}
	out.Counts = page.Counts
	members.Unassigned = true
	page, err = s.issueDeliveryPage(ctx, a, scope, members)
	if err != nil {
		return nil, err
	}
	out.Unassigned = page.Counts
	members.Unassigned = false
	filter := model.IssueFilter{Kind: model.IssueMilestone, State: "all", Limit: 200}
	for {
		milestones, err := s.issuePage(ctx, scope, filter)
		if err != nil {
			return nil, err
		}
		for _, milestone := range milestones.Issues {
			members.Milestone = milestone.ID
			progress, err := s.issueDeliveryPage(ctx, a, scope, members)
			if err != nil {
				return nil, err
			}
			out.Milestones = append(out.Milestones, apicontract.IssueMilestone{Issue: milestone, Counts: progress.Counts})
		}
		if milestones.NextBefore == 0 {
			return out, nil
		}
		filter.Before = milestones.NextBefore
	}
}
