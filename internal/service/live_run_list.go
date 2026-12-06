package service

import (
	"context"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// heldRunPage filters live candidates before the requested page limit.
func (s *Service) heldRunPage(ctx context.Context, a actor.Actor, f stateport.RunFilter) (apicontract.RunPage, error) {
	page := apicontract.RunPage{Runs: []apicontract.RunRecord{}, ServerTime: s.c.Now()}
	want := f.Limit
	f.Limit = stateport.RunPageLimit
	for {
		rows, err := s.c.Runs.Runs(ctx, f)
		if err != nil {
			return page, err
		}
		for _, r := range rows {
			live := s.listedHolds(ctx, r)
			if len(live.holds) == 0 && live.err == nil {
				continue
			}
			v, err := s.viewWithHolds(ctx, a, r, live)
			if err != nil {
				return apicontract.RunPage{}, err
			}
			page.Runs = append(page.Runs, apicontract.RunRecord{RunSummary: v, Advisory: resourceWaitAdvisory(v, s.c.Now()), RunCause: r.Origin.RunCause, SelectedFile: r.Origin.RequestedFile})
			if len(page.Runs) == want {
				page.NextCursor = r.ID
				return page, nil
			}
		}
		if len(rows) < f.Limit {
			return page, nil
		}
		f.Cursor = rows[len(rows)-1].ID
	}
}
