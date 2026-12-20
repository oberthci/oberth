package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) otherOpenHolds(ctx context.Context, r stateport.Run, target model.HeldNotice) string {
	if !r.HoldCandidate() || terminal(r.Status) {
		return ""
	}
	rows, err := s.c.Holds.List(ctx, r)
	if err != nil {
		s.c.OnError(fmt.Errorf("read sibling holds for run %s: %w", r.ID, err))
		return ""
	}
	return s.openHoldLine(ctx, r, target, rows)
}

func (s *Service) openHoldLine(ctx context.Context, r stateport.Run, target model.HeldNotice, rows []model.LiveHold) string {
	names := r.StepNames()
	now := s.c.Now()
	var offers []model.HeldNotice
	var lines []string
	for _, h := range rows {
		if h.State != "held" || !h.BoundTo(r.ID) || isHoldAnswerTarget(target, h, names.StepSelector(h.Step), len(rows)) {
			continue
		}
		left := s.holdEnd(h).Sub(now)
		if left <= 0 {
			continue
		}
		offers = append(offers, h.HeldNotice)
		lines = append(lines, fmt.Sprintf("%s (%ds left)", names.StepSelector(h.Step), (left+time.Second-1)/time.Second))
	}
	if len(offers) == 0 {
		return ""
	}
	open, err := s.c.HoldStore.UnclaimedHolds(ctx, r.ID, r.Origin.NativeUID(), offers)
	if err != nil {
		s.c.OnError(fmt.Errorf("read unclaimed holds for run %s: %w", r.ID, err))
		return ""
	}
	var summaries []string
	for _, index := range open {
		summaries = append(summaries, lines[index])
	}
	return strings.Join(summaries, ", ")
}

func isHoldAnswerTarget(target model.HeldNotice, h model.LiveHold, selector string, total int) bool {
	switch {
	case target.PodUID != "" && target.PodUID == h.PodUID:
		return true
	case target.NodeID != "":
		return target.Step == h.Step
	case target.Step != "":
		return target.Step == selector
	default:
		return target.PodUID == "" && total == 1
	}
}
