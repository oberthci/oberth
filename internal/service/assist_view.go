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
	counts, err := s.c.HoldStore.HoldCounts(ctx, r.ID)
	if err != nil {
		return err
	}
	out.HoldCounts = counts
	limit := pageLimit(q.AssistLimit, 50)
	h, err := s.c.HoldStore.AssistHistory(ctx, r.ID, q.AssistAfter, limit)
	if err != nil {
		return err
	}
	return s.presentCyclePage(ctx, r, out, h)
}

func (s *Service) presentCyclePage(ctx context.Context, r stateport.Run, out *apicontract.RunRecord, h model.AssistHistory) error {
	out.AssistCount, out.AssistSteps = h.Count, slices.Clone(h.Steps)
	for i := range out.AssistSteps {
		out.AssistSteps[i] = r.StepNames().StepSelector(out.AssistSteps[i])
	}
	if err := s.stepAssistance(ctx, r, h, out.Steps); err != nil {
		return err
	}
	var err error
	out.AssistDetail, err = s.runAssistDetail(ctx, r, h)
	if err != nil {
		return err
	}
	out.AssistPatch = &stepmodel.AssistPatch{PatchDigest: h.Patch.Digest, Bytes: h.Patch.Size, State: h.Patch.State, Version: h.Patch.Version}
	out.AssistCycles, err = s.cycleRecords(ctx, r, h.Cycles)
	if err != nil {
		return err
	}

	if len(h.Cycles) > 0 && h.Cycles[len(h.Cycles)-1].Sequence < h.LastSequence {
		next := h.Cycles[len(h.Cycles)-1].Sequence
		out.NextAssistAfter = &next
	}
	return nil
}

func (s *Service) assistSummary(ctx context.Context, r stateport.Run, v *stepmodel.RunSummary, detail bool) error {
	if r.Origin.AssistRequested || r.Origin.Assisted {
		h, err := s.c.HoldStore.AssistHistory(ctx, r.ID, 0, 1)
		if err != nil {
			return err
		}
		v.AssistCount, v.AssistSteps = h.Count, slices.Clone(h.Steps)
		for i := range v.AssistSteps {
			v.AssistSteps[i] = r.StepNames().StepSelector(v.AssistSteps[i])
		}
		p := h.Patch
		v.AssistPatch = &stepmodel.AssistPatch{PatchDigest: p.Digest, Bytes: p.Size, Version: p.Version, State: p.State}
		if !detail {
			v.AssistDetail, err = s.runAssistDetail(ctx, r, h)
			return err
		}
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
	if (step.Status == stepmodel.StepPending || step.Status == stepmodel.StepQueued) && len(step.Attempts) > 0 && step.Attempts[len(step.Attempts)-1].Attempt > 1 {
		return true
	}
	return step.Status == stepmodel.StepHeld || step.Status == stepmodel.StepRunning || step.Status == stepmodel.StepUnknown && step.HoldAvailabilityUnknown
}

func (s *Service) stepAssistance(ctx context.Context, r stateport.Run, h model.AssistHistory, steps []stepmodel.RunStep) error {
	active := !terminal(r.Status)
	for i := range steps {
		step := &steps[i]
		step.AssistCount = h.StepCounts[step.Path]
		step.AssistState = stepAssistState(*step, h.StepOutcomes[step.Path], active)
		detail, err := s.assistDetail(ctx, r, h.LatestCycles[step.Path])
		if err != nil {
			return err
		}
		step.AssistDetail = detail
	}
	return nil
}

func (s *Service) cycleRecords(ctx context.Context, r stateport.Run, records []model.AssistCycle) ([]apicontract.AssistCycle, error) {
	var cycles []apicontract.AssistCycle
	for _, c := range records {
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: model.HeldNotice{Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation}}, "")
		q.Cycle.NativeUID = c.NativeUID
		record, err := s.c.HoldStore.HoldRecord(ctx, q)
		if err != nil {
			return nil, err
		}
		c.Cause = lastAnswerCause(c, record)

		cycles = append(cycles, apicontract.AssistCycle{ResumedBy: record.ResumedBy, ResumedAt: record.ResumedAt, ExecCount: record.ExecCount, Refusals: record.Refusals, RefusalCount: record.RefusalCount, Sequence: c.Sequence, Step: r.StepNames().StepSelector(c.Step), Actor: c.Actor, Generation: c.Generation, StartedAt: c.StartedAt, FinishedAt: c.FinishedAt, Outcome: c.Outcome, Cause: c.Cause, Exit: c.Exit, PatchSHA256: c.Patch.Digest, PatchBytes: c.Patch.Size, PatchState: c.Patch.State})
	}
	return cycles, nil
}

// lastAnswerCause names a refusal only when it is the cycle's last answer: an
// accepted resume after it answers the cycle with the resumed step's outcome,
// and a cycle that ended after an accepted resume keeps its own cause, or none.
func lastAnswerCause(c model.AssistCycle, record model.HoldRecord) string {
	if c.Cause != "" || len(record.Refusals) == 0 {
		return c.Cause
	}
	last := record.Refusals[len(record.Refusals)-1]
	if record.ResumedAt != nil && (!last.At.After(*record.ResumedAt) || stateport.CheckAssistCycleOpen(c) != nil) {
		return c.Cause
	}
	return last.Reason
}
