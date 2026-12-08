package service

import (
	"context"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func (s *Service) cyclePage(ctx context.Context, r stateport.Run, q runQuery, out *apicontract.RunRecord) error {
	if r.Origin.HasAssistance() {
		out.AssistanceExclusion = r.Origin.AssistanceExclusion
	}
	if q.AssistAfter < 0 || q.AssistLimit < 0 || q.AssistLimit > 200 {
		return bad("assist page")
	}
	if !r.Origin.AssistRequested && !r.Origin.Assisted {
		out.AssistanceExclusion = currentExclusion(out, nil)
		return nil
	}
	limit := pageLimit(q.AssistLimit, 50)
	h, err := s.c.HoldStore.AssistHistory(ctx, r.ID, q.AssistAfter, limit)
	if err != nil {
		return err
	}
	out.AssistanceExclusion = currentExclusion(out, h.StepOutcomes)
	out.AssistCount, out.AssistSteps = h.Count, h.Steps
	stepAssistance(r, h, out.Steps)
	out.AssistPatch = &stepmodel.AssistPatch{PatchDigest: h.Patch.Digest, Bytes: h.Patch.Size, State: h.Patch.State, Version: h.Patch.Version}
	for _, c := range h.Cycles {
		out.AssistCycles = append(out.AssistCycles, apicontract.AssistCycle{Sequence: c.Sequence, Step: c.Step, Actor: c.Actor, Generation: c.Generation, StartedAt: c.StartedAt, FinishedAt: c.FinishedAt, Outcome: c.Outcome, Cause: c.Cause, Exit: c.Exit, PatchSHA256: c.Patch.Digest, PatchBytes: c.Patch.Size, PatchState: c.Patch.State})
	}
	if len(h.Cycles) > 0 && h.Cycles[len(h.Cycles)-1].Sequence < h.LastSequence {
		next := h.Cycles[len(h.Cycles)-1].Sequence
		out.NextAssistAfter = &next
	}
	return nil
}

// Evidence stays frozen in storage; the public header describes the current hold.
func currentExclusion(view *apicontract.RunRecord, outcomes map[string]string) model.AssistanceExclusion {
	cause := view.AssistanceExclusion
	if cause.Reason != model.AssistanceHeld {
		return cause
	}
	live := view.DisplayReason == "held for debugging" || slices.ContainsFunc(view.Steps, func(step stepmodel.RunStep) bool { return step.Path == cause.Step && step.Status == stepmodel.StepHeld })
	outcome := outcomes[cause.Step]
	if terminal(view.Status) || !live && (view.DisplayReason == model.HoldClosedReason || outcome != "" && outcome != "open") {
		cause.Reason = model.HoldClosedReason
	}
	return cause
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
func stepAssistState(step stepmodel.RunStep, outcome string, active bool) string {
	if step.AssistCount == 0 && outcome == "" {
		return ""
	}
	if outcome == "abandoned" || outcome == "expired" || step.Status == stepmodel.StepFailed {
		return "gave-up"
	}
	live := active && liveAssistStep(step)
	if !live && step.Status != stepmodel.StepPassed {
		return "gave-up"
	}
	if outcome == "passed" || step.Status == stepmodel.StepPassed {
		return "fixed"
	}
	return "picked-up"
}

func liveAssistStep(step stepmodel.RunStep) bool {
	return step.Status == stepmodel.StepHeld || step.Status == stepmodel.StepRunning || step.Status == stepmodel.StepUnknown && step.DisplayReason == "hold state unknown"
}

func stepAssistance(r stateport.Run, h model.AssistHistory, steps []stepmodel.RunStep) {
	active := !terminal(r.Status)
	for i := range steps {
		step := &steps[i]
		step.AssistCount = h.StepCounts[step.Path]
		step.AssistState = stepAssistState(*step, h.StepOutcomes[step.Path], active)
	}
}
