package service

import (
	"context"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/stateport"
)

// Count the same live membership as held lists, across every scoped page.
func (s *Service) liveHeldCountGroups(ctx context.Context, f stateport.RunFilter) ([]stateport.RunCountGroup, error) {
	cutoff := s.c.Now().Add(-admissioncontract.MaxHoldTTL - time.Minute)
	f.HoldFinishedSince = &cutoff
	f.Limit = stateport.RunPageLimit
	counts := map[stateport.RunCountGroup]int{}
	for {
		rows, err := s.c.Runs.Runs(ctx, f)
		if err != nil {
			return nil, err
		}
		for _, r := range rows {
			if s.listedHolds(ctx, r).present() {
				counts[stateport.RunCountGroup{Repo: r.Repo, Status: r.Status}]++
			}
		}
		if len(rows) < f.Limit {
			break
		}
		f.Cursor = rows[len(rows)-1].ID
	}
	groups := make([]stateport.RunCountGroup, 0, len(counts))
	for g, n := range counts {
		g.Count = n
		groups = append(groups, g)
	}
	return groups, nil
}
