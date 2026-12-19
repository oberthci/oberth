package service

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

func (s *Service) runAssistDetail(ctx context.Context, r stateport.Run, h model.AssistHistory) (string, error) {
	var latest model.AssistCycle
	for _, c := range h.LatestCycles {
		if c.Sequence > latest.Sequence {
			latest = c
		}
	}
	return s.assistDetail(ctx, r, latest)
}

func (s *Service) assistDetail(ctx context.Context, r stateport.Run, c model.AssistCycle) (string, error) {
	patched := c.Patch.State == "sealed"
	switch c.Outcome {
	case "abandoned":
		if patched {
			return "held, patched and released", nil
		}
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: model.HeldNotice{Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation}}, "")
		q.Cycle.NativeUID = c.NativeUID
		record, err := s.c.HoldStore.HoldRecord(ctx, q)
		if err != nil {
			return "", err
		}
		if record.ClaimedBy != "" {
			return "held, claimed by " + record.ClaimedBy + ", released without a patch", nil
		}
		return "held, released without a patch", nil
	case "passed", "failed":
		action := "resumed without a patch"
		if patched {
			action = "patched and resumed"
		}
		if c.Outcome == "passed" {
			return action + ", passed", nil
		}
		return action + ", failed again", nil
	default:
		return "", nil
	}
}
