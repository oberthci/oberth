package service

import (
	"context"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) runListPage(ctx context.Context, a actor.Actor, f stateport.RunListFilter) (apicontract.RunPage, error) {
	snapshots := map[string]holdSnapshot{}
	result, err := s.c.Runs.ReadRunList(ctx, f, func(r stateport.Run) bool {
		if !r.HoldCandidate() {
			return false
		}
		live := s.listedHolds(ctx, r)
		snapshots[r.ID] = live
		return live.present()
	})
	page := apicontract.RunPage{Runs: []apicontract.RunRecord{}, Counts: result.Counts, Suggestions: result.Suggestions, ServerTime: s.c.Now(), Total: result.Total, Offset: result.Offset}
	if err != nil {
		return page, err
	}
	for _, r := range result.Runs {
		r.Steps = nil
		r.NextStepOffset = nil
		live := snapshots[r.ID]
		record, err := s.record(ctx, a, r, runRecordOptions{holds: &live})
		if err != nil {
			return page, err
		}
		record.Patched = r.Status == "passed" && r.Patched
		page.Runs = append(page.Runs, record)
	}
	runPageCursors(&page)
	return page, nil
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
