package service

import (
	"context"

	"github.com/oberthci/oberth/internal/apicontract"
)

func (s *Service) prepareIssueView(ctx context.Context, c apicontract.Caller, q apicontract.IssueListArgs) (apicontract.Call[apicontract.IssuePage], error) {
	rows, err := s.PrepareIssueList(ctx, c, q)
	if err != nil || !q.Workspace || q.Priority == "" {
		return rows, err
	}
	// Summary priorities span all open issues; other counts retain the row filter.
	q.Priority, q.Workspace, q.WorkspaceMilestone = "", false, 0
	q.Limit, q.Before, q.After = 1, 0, 0
	totals, err := s.PrepareIssueList(ctx, c, q)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (apicontract.IssuePage, error) {
		page, err := rows(ctx)
		if err != nil {
			return page, err
		}
		all, err := totals(ctx)
		if err != nil {
			return apicontract.IssuePage{}, err
		}
		page.Counts.High, page.Counts.Medium, page.Counts.Low = all.Counts.High, all.Counts.Medium, all.Counts.Low
		return page, nil
	}, nil
}
