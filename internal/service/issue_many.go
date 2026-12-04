package service

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func (s *Service) PrepareIssueGetMany(ctx context.Context, c apicontract.Caller, q apicontract.IssueGetManyArgs) (apicontract.Call[apicontract.IssueManyResult], error) {
	a, err := s.peopleAllow(ctx, c.Actor, "issue_get_many")
	if err != nil {
		return nil, err
	}
	windows, err := s.issueWindows(q.StaleAfter, q.ActiveStaleAfter)
	if err != nil {
		return nil, err
	}
	ids := slices.Clone(q.IDs)
	return bounded(func(ctx context.Context) (apicontract.IssueManyResult, error) {
		return authorizedRead(ctx, s, readAuthority{a, "issue_get_many"}, func(ctx context.Context, a actor.Actor) (apicontract.IssueManyResult, error) {
			out := apicontract.IssueManyResult{Issues: []apicontract.IssueResult{}}
			rows := make([]model.Issue, len(ids))
			for i, id := range ids {
				v, err := s.issue(ctx, a, id)
				row := apicontract.IssueResult{ID: id}
				if err != nil {
					row.Error = publicIssueError(err)
				} else {
					rows[i] = withoutExpiredLock(v, s.c.Now())
				}
				out.Issues = append(out.Issues, row)
			}
			// Bulk reads omit activity and enrich the visible issues in one batch.
			if err := s.issueDeliveries(ctx, a, rows); err != nil {
				for i := range rows {
					rows[i].Delivery = ""
				}
			}
			return finishIssueMany(out, rows, windows, s.c.Now())
		})
	}), nil
}

func finishIssueMany(out apicontract.IssueManyResult, rows []model.Issue, windows model.IssueWindows, now time.Time) (apicontract.IssueManyResult, error) {
	remaining := issueBytes - 32 - len(rows)*512
	if len(rows) == 1 {
		remaining = issueReadBytes
	}
	for i := range rows {
		if out.Issues[i].Error != nil {
			continue
		}
		rows[i].Stale = windows.Stale(rows[i], now)
		raw, err := json.Marshal(rows[i])
		if err != nil {
			return out, err
		}
		if len(raw) > remaining {
			out.Issues[i].Error = issueReadAlone(out.Issues[i].ID)
		} else {
			remaining -= len(raw)
			out.Issues[i].Issue = &rows[i]
		}
	}
	return out, nil
}
