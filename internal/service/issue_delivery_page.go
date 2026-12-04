package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// Delivery is read-time evidence. Apply it before counting or paging, so a
// milestone bar and a delivery filter describe all members, not just one page.
func (s *Service) issueDeliveryPage(ctx context.Context, a actor.Actor, scope stateport.IssueScope, f model.IssueFilter) (apicontract.IssuePage, error) {
	out := apicontract.IssuePage{Issues: []model.Issue{}, Finished: &apicontract.IssueFinished{}}
	rows, err := s.issueDeliveryRows(ctx, a, scope, f)
	if err != nil {
		return out, err
	}
	var selected []model.Issue
	for _, v := range rows {
		status := string(v.WorkStatus)
		if v.Delivery == "landed" || v.Delivery == "released" {
			status = v.Delivery
		}
		countIssueDelivery(&out, v, status)
		if (f.State == "all" || string(v.State) == f.State) && (f.WorkStatus == "" || string(f.WorkStatus) == status) && (!f.Stale || v.Stale) {
			selected = append(selected, v)
		}
	}
	pageIssueDelivery(&out, selected, f)
	return out, nil
}

func (s *Service) issueDeliveryRows(ctx context.Context, a actor.Actor, scope stateport.IssueScope, f model.IssueFilter) ([]model.Issue, error) {
	scan := f
	scan.State, scan.WorkStatus, scan.Stale = "all", "", false
	scan.Before, scan.After, scan.Limit = 0, 0, 200
	var rows []model.Issue
	deliveryCtx, cancel := deliveryContext(ctx)
	defer cancel()
	deliveryFailed := false
	for {
		page, err := s.issuePage(ctx, scope, scan)
		if err != nil {
			return nil, err
		}
		if !deliveryFailed {
			deliveryFailed = s.issueDeliveries(deliveryCtx, a, page.Issues) != nil
		}
		for i := range page.Issues {
			page.Issues[i].Stale = f.Windows.Stale(page.Issues[i], s.c.Now())
		}
		rows = append(rows, page.Issues...)
		if page.NextBefore == 0 {
			break
		}
		scan.Before = page.NextBefore
	}
	if deliveryFailed {
		for i := range rows {
			rows[i].Delivery = ""
			rows[i].Stale = f.Windows.Stale(rows[i], s.c.Now())
		}
	}
	return rows, nil
}

func pageIssueDelivery(out *apicontract.IssuePage, selected []model.Issue, f model.IssueFilter) {
	start, end := 0, len(selected)
	for i, v := range selected {
		if f.Before > 0 && v.ID >= f.Before {
			start = i + 1
		}
	}
	if f.After > 0 {
		end = 0
		for _, v := range selected {
			if v.ID > f.After {
				end++
			}
		}
		start = max(0, end-f.Limit)
	}
	end = min(end, start+f.Limit)
	out.Issues = append(out.Issues, selected[start:end]...)
	out.Total, out.Offset = len(selected), start
	if n := len(out.Issues); n > 0 {
		if start > 0 {
			out.NextAfter = out.Issues[0].ID
		}
		if start+n < out.Total {
			out.NextBefore = out.Issues[n-1].ID
		}
	}
}

func countIssueDelivery(page *apicontract.IssuePage, v model.Issue, status string) {
	c := &page.Counts
	if v.State == model.IssueClosed {
		c.Closed++
		return
	}
	c.Open++
	totals := map[string]*int{"todo": &c.Todo, "active": &c.Active, "waiting": &c.Waiting, "review": &c.Review, "landed": &c.Landed, "released": &c.Released}
	if total := totals[status]; total != nil {
		(*total)++
	}
	if v.Stale {
		c.Stale++
	}
	if status == "landed" || status == "released" {
		page.Finished.Count++
		if page.Finished.OldestAt == nil || v.UpdatedAt.Before(*page.Finished.OldestAt) {
			page.Finished.OldestAt = new(v.UpdatedAt)
		}
	}
}
