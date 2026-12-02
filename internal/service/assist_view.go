package service

import (
	"context"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"slices"
)

func (s *Service) cyclePage(ctx context.Context, r stateport.Run, q runQuery, out *apicontract.RunRecord) error {
	if q.AssistAfter < 0 || q.AssistLimit < 0 || q.AssistLimit > 200 {
		return bad("assist page")
	}
	if !r.Origin.AssistRequested && !r.Origin.Assisted {
		return nil
	}
	limit := pageLimit(q.AssistLimit, 50)
	h, err := s.c.HoldStore.AssistHistory(ctx, r.ID, q.AssistAfter, limit)
	if err != nil {
		return err
	}
	out.AssistCount, out.AssistSteps = h.Count, h.Steps
	s.stepAssistance(ctx, r, h, out.Steps)
	out.AssistPatch = &stepmodel.AssistPatch{PatchDigest: h.Patch.Digest, Bytes: h.Patch.Size, State: h.Patch.State, Version: h.Patch.Version}
	for _, c := range h.Cycles {
		out.AssistCycles = append(out.AssistCycles, apicontract.AssistCycle{Sequence: c.Sequence, Step: c.Step, Actor: c.Actor, Generation: c.Generation, StartedAt: c.StartedAt, FinishedAt: c.FinishedAt, Outcome: c.Outcome, Cause: c.Cause, Exit: c.Exit, PatchSHA256: c.Patch.Digest, PatchBytes: c.Patch.Size, PatchState: c.Patch.State})
	}
	if len(h.Cycles) > 0 && h.Cycles[len(h.Cycles)-1].Sequence < h.Count {
		next := h.Cycles[len(h.Cycles)-1].Sequence
		out.NextAssistAfter = &next
	}
	return nil
}

func (s *Service) assistSummary(ctx context.Context, r stateport.Run, v *stepmodel.RunSummary) error {
	if r.Origin.AssistRequested || r.Origin.Assisted {
		h, err := s.c.HoldStore.AssistHistory(ctx, r.ID, 0, 1)
		if err != nil {
			return err
		}
		v.AssistCount, v.AssistSteps = h.Count, h.Steps
		p := h.Patch
		v.AssistPatch = &stepmodel.AssistPatch{PatchDigest: p.Digest, Bytes: p.Size, Version: p.Version, State: p.State}
	}

	return nil
}

// Grey requires a live hold or running step; final native states end the fix.
func stepAssistState(step stepmodel.RunStep, outcome string, active, held bool) string {
	if step.AssistCount == 0 {
		return ""
	}
	if outcome == "abandoned" || outcome == "expired" || step.Status == stepmodel.StepFailed {
		return "gave-up"
	}
	live := active && (held || step.Status == stepmodel.StepRunning)
	if !live && step.Status != stepmodel.StepPassed {
		return "gave-up"
	}
	if outcome == "passed" || step.Status == stepmodel.StepPassed {
		return "fixed"
	}
	return "picked-up"
}

func (s *Service) stepAssistance(ctx context.Context, r stateport.Run, h model.AssistHistory, steps []stepmodel.RunStep) {
	var holds []model.LiveHold
	active := !terminal(r.Status)
	if active && h.Count > 0 {
		holds, _ = s.liveHolds(ctx, r)
	}
	for i := range steps {
		step := &steps[i]
		step.AssistCount = h.StepCounts[step.Path]
		held := slices.ContainsFunc(holds, func(h model.LiveHold) bool {
			return h.Step == step.Path && h.State == "held" && !h.AvailabilityUnknown && selectedHoldBinding(r, h)
		})
		step.AssistState = stepAssistState(*step, h.StepOutcomes[step.Path], active, held)
	}
}
