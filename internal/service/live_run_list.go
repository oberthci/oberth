package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// walkLiveRuns bounds candidate history and shares live observations across list/count reads.
// A minute-stable SQL bound is inclusive; listedHolds applies the exact window.
func (s *Service) walkLiveRuns(ctx context.Context, f stateport.RunFilter, visit func(stateport.Run, holdSnapshot) (bool, error)) error {
	cutoff := s.liveRunCutoff()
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

func (s *Service) liveRunCutoff() time.Time {
	return s.c.Now().Add(-admissioncontract.MaxHoldTTL - time.Minute).Truncate(time.Minute)
}
