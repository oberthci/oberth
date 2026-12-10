package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// walkLiveRuns bounds candidate history and shares live observations across list/count reads.
// A minute-stable SQL bound is inclusive; listedHolds applies the exact window.
func (s *Service) walkLiveRuns(ctx context.Context, f stateport.RunFilter, visit func(stateport.Run, holdSnapshot) (bool, error)) error {
	cutoff := s.c.Now().Add(-admissioncontract.MaxHoldTTL - time.Minute).Truncate(time.Minute)
	f.HoldFinishedSince = &cutoff
	f.Limit = stateport.RunPageLimit
	for {
		rows, err := s.c.Runs.Runs(ctx, f)
		if err != nil {
			return err
		}
		for _, r := range rows {
			stop, err := visit(r, s.listedHolds(ctx, r))
			if err != nil || stop {
				return err
			}
		}
		if len(rows) < f.Limit {
			return nil
		}
		f.Cursor = rows[len(rows)-1].ID
	}
}

// liveRunPage partitions active Running rows from Held with the same live predicate.
func (s *Service) liveRunPage(ctx context.Context, a actor.Actor, f stateport.RunFilter, held bool) (apicontract.RunPage, error) {
	page := apicontract.RunPage{Runs: []apicontract.RunRecord{}, ServerTime: s.c.Now()}
	if held && f.Active {
		return page, nil
	}
	want := f.Limit
	err := s.walkLiveRuns(ctx, f, func(r stateport.Run, live holdSnapshot) (bool, error) {
		if live.present() != held {
			return false, nil
		}
		if !held {
			r.Steps = nil
			r.NextStepOffset = nil
		}
		record, err := s.record(ctx, a, r, runRecordOptions{holds: &live})
		if err != nil {
			return false, err
		}
		page.Runs = append(page.Runs, record)
		if len(page.Runs) == want {
			page.NextCursor = r.ID
			return true, nil
		}
		return false, nil
	})
	return page, err
}
