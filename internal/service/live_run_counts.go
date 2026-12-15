package service

import (
	"context"
	"github.com/oberthci/oberth/internal/stateport"
)

// Count the same live membership as held lists, across every scoped page.
func (s *Service) liveHeldCountGroups(ctx context.Context, f stateport.RunFilter) ([]stateport.RunCountGroup, error) {
	f.HoldCandidatesOnly = true
	counts := map[stateport.RunCountGroup]int{}
	err := s.walkLiveRuns(ctx, f, func(r stateport.Run, live holdSnapshot) (bool, error) {
		if live.present() {
			counts[stateport.RunCountGroup{Repo: r.Repo, Status: r.Status}]++
		}
		return false, nil
	})
	if err != nil {
		return nil, err
	}
	groups := make([]stateport.RunCountGroup, 0, len(counts))
	for g, n := range counts {
		g.Count = n
		groups = append(groups, g)
	}
	return groups, nil
}
