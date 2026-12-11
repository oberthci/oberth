package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) runListPage(ctx context.Context, a actor.Actor, f stateport.RunFilter) (apicontract.RunPage, error) {
	rows, err := s.c.Runs.Runs(ctx, f)
	if err != nil {
		return apicontract.RunPage{}, err
	}
	page := apicontract.RunPage{Runs: []apicontract.RunRecord{}, ServerTime: s.c.Now()}
	for _, r := range rows {
		r.Steps = nil
		r.NextStepOffset = nil
		live := s.listedHolds(ctx, r)
		record, err := s.record(ctx, a, r, runRecordOptions{holds: &live})
		if err != nil {
			return apicontract.RunPage{}, err
		}
		page.Runs = append(page.Runs, record)
	}
	all := f
	all.Cursor = ""
	all.Before = 0
	all.Newer = false
	page.Total, err = s.runPageCount(ctx, all)
	if err != nil {
		return page, err
	}
	if len(rows) > 0 {
		all.AfterSequence = rows[0].Sequence
		page.Offset, err = s.runPageCount(ctx, all)
		if err != nil {
			return page, err
		}
	} else if !f.Newer && f.Cursor != "" {
		page.Offset = page.Total
	}
	runPageCursors(&page)
	return page, nil
}

func (s *Service) runPageCount(ctx context.Context, f stateport.RunFilter) (int, error) {
	groups, err := s.c.Runs.RunCountGroups(ctx, f)
	total := 0
	for _, group := range groups {
		total += group.Count
	}
	return total, err
}

func runPageCursors(page *apicontract.RunPage) {
	if len(page.Runs) == 0 {
		return
	}
	if page.Offset > 0 {
		page.NextAfter = page.Runs[0].ID
	}
	if page.Offset+len(page.Runs) < page.Total {
		page.NextCursor = page.Runs[len(page.Runs)-1].ID
	}
}

func runPageSelectors(q runQuery) error {
	if q.Before != "" && q.After != "" {
		return bad("after")
	}
	for _, cursor := range []struct{ name, value string }{{"before", q.Before}, {"after", q.After}} {
		if cursor.value != "" && !validRunID(cursor.value) {
			return bad(cursor.name)
		}
	}
	return nil
}
