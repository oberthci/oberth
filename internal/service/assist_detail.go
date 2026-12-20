package service

import (
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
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
	patched := c.Patch.State == "sealed" && c.Patch.Size > 0
	switch c.Outcome {
	case "lost":
		receipt, err := s.cycleEndReceipt(ctx, r, c)
		if stateport.HoldReceiptOutcome(receipt) == string(stepmodel.StepFailed) {
			return holdLossDetail(receipt.Reason), nil
		}
		return "", err
	case "abandoned":
		return s.releasedAssistDetail(ctx, r, c, patched)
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

// An abandon intent closes the cycle before the helper confirms release.
func (s *Service) releasedAssistDetail(ctx context.Context, r stateport.Run, c model.AssistCycle, patched bool) (string, error) {
	q := holdCycleIntent(r, model.LiveHold{HeldNotice: model.HeldNotice{Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation}}, "")
	q.Cycle.NativeUID = c.NativeUID
	release, err := s.c.HoldStore.HoldRelease(ctx, q)
	if err != nil || release == "pending" {
		return "", err
	}
	if patched {
		return "held, patched and released", nil
	}
	record, err := s.c.HoldStore.HoldRecord(ctx, q)
	if err != nil {
		return "", err
	}
	if record.ClaimedBy != "" {
		return "held, claimed by " + record.ClaimedBy + ", released without a patch", nil
	}
	return "held, released without a patch", nil
}

func holdLossDetail(cause string) string {
	return string(stepmodel.StepFailed) + " · " + cause
}
