package service

import (
	"cmp"
	"context"
	"encoding/json"
	"slices"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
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
	return s.stepAssistance(ctx, r, h, out)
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

func stepAssistState(step stepmodel.RunStep, outcome string, active bool) string {
	if outcome == string(stepmodel.StepFailed) {
		return outcome
	}
	if end := stepmodel.HoldEndOutcome(outcome); end != "" {
		return end
	}
	if step.Diagnostic != nil {
		for _, fact := range step.Diagnostic.FailureFacts {
			if fact.IsHoldEnding() {
				if end := stepmodel.HoldEndOutcome(fact.Reason); end != "" {
					return end
				}
			}
		}
	}
	if step.AssistCount > 0 && active && liveAssistStep(step) {
		return stepmodel.HoldOpened
	}
	return ""
}

func liveAssistStep(step stepmodel.RunStep) bool {
	if (step.Status == stepmodel.StepPending || step.Status == stepmodel.StepQueued) && len(step.Attempts) > 0 && step.Attempts[len(step.Attempts)-1].Attempt > 1 {
		return true
	}
	return step.Status == stepmodel.StepHeld || step.Status == stepmodel.StepRunning || step.Status == stepmodel.StepUnknown && step.HoldAvailabilityUnknown
}

func (s *Service) stepAssistance(ctx context.Context, r stateport.Run, h model.AssistHistory, out *apicontract.RunRecord) error {
	ends, causes, err := s.stepHoldEndings(ctx, r, h, out)
	if err != nil {
		return err
	}
	active := !terminal(r.Status)
	for i := range out.Steps {
		step := &out.Steps[i]
		step.AssistCount = h.StepCounts[step.Path]
		outcome := ends[step.Path]
		if outcome == "" {
			outcome = stateport.HoldEnding(h.StepOutcomes[step.Path], model.HoldEnd{}, false)
		}
		step.AssistState = stepAssistState(*step, outcome, active)
		if cause := causes[step.Path]; cause != "" {
			step.AssistDetail = holdLossDetail(cause)
			continue
		}
		latest := h.LatestCycles[step.Path]
		if stepmodel.HoldEndOutcome(latest.Outcome) != step.AssistState {
			continue
		}
		detail, err := s.assistDetail(ctx, r, latest)
		if err != nil {
			return err
		}
		step.AssistDetail = detail
	}
	return nil
}

func (s *Service) stepHoldEndings(ctx context.Context, r stateport.Run, h model.AssistHistory, out *apicontract.RunRecord) (map[string]string, map[string]string, error) {
	if out.HoldCounts != nil {
		return out.HoldCounts.StepEnds, out.HoldCounts.StepEndCauses, nil
	}
	if len(out.Steps) == 0 {
		return nil, nil, nil
	}
	ends, causes, err := s.newerStepHoldEnds(ctx, r, h.StepCycles)
	if err != nil {
		return nil, nil, err
	}
	for _, step := range out.Steps {
		c, ok := h.StepCycles[step.Path]
		if !ok || ends[step.Path] != "" {
			continue
		}
		outcome, receipt, err := s.stepCycleEnding(ctx, r, c)
		if err != nil {
			return nil, nil, err
		}
		ends[step.Path] = outcome
		causes = stateport.RecordStepLossCause(causes, step.Path, outcome, receipt.Reason)
	}
	return ends, causes, nil
}

func (s *Service) stepCycleEnding(ctx context.Context, r stateport.Run, c model.AssistCycle) (string, model.HoldEnd, error) {
	receipt, err := s.cycleEndReceipt(ctx, r, c)
	if err != nil {
		return "", receipt, err
	}
	var release string
	if receipt.Outcome == "" && c.NativeUID == r.Origin.NativeUID() && stepmodel.HoldEndOutcome(c.Outcome) == stepmodel.HoldReleased {
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: cycleNotice(r, c)}, "")
		release, err = s.c.HoldStore.HoldRelease(ctx, q)
		if err != nil {
			return "", receipt, err
		}
	}
	end := stateport.HoldEnding(c.Outcome, receipt, release == "released")
	if end == "" && c.Outcome == "open" {
		record, err := s.c.HoldStore.HoldRecord(ctx, holdCycleIntent(r, model.LiveHold{HeldNotice: cycleNotice(r, c)}, ""))
		return stateport.PendingResume(c, record.Dispatched), receipt, err
	}
	return end, receipt, nil
}

func cycleNotice(r stateport.Run, c model.AssistCycle) model.HeldNotice {
	return model.HeldNotice{RunID: r.ID, Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation}
}

func (s *Service) cycleRecords(ctx context.Context, r stateport.Run, records []model.AssistCycle) ([]apicontract.AssistCycle, error) {
	var cycles []apicontract.AssistCycle
	for _, c := range records {
		q := holdCycleIntent(r, model.LiveHold{HeldNotice: cycleNotice(r, c)}, "")
		q.Cycle.NativeUID = c.NativeUID
		record, err := s.c.HoldStore.HoldRecord(ctx, q)
		if err != nil {
			return nil, err
		}
		c, err = s.resolveCycleEnding(ctx, r, c, record)
		if err != nil {
			return nil, err
		}

		cycles = append(cycles, apicontract.AssistCycle{ResumedBy: record.ResumedBy, ResumedAt: record.ResumedAt, ExecCount: record.ExecCount, Refusals: record.Refusals, RefusalCount: record.RefusalCount, Sequence: c.Sequence, Step: r.StepNames().StepSelector(c.Step), Actor: c.Actor, Generation: c.Generation, StartedAt: c.StartedAt, FinishedAt: c.FinishedAt, Outcome: c.Outcome, Cause: c.Cause, Exit: c.Exit, PatchSHA256: c.Patch.Digest, PatchBytes: c.Patch.Size, PatchState: c.Patch.State})
	}
	return cycles, nil
}

func (s *Service) cycleEndReceipt(ctx context.Context, r stateport.Run, c model.AssistCycle) (model.HoldEnd, error) {
	var receipt model.HoldEnd
	if c.NativeUID != r.Origin.NativeUID() {
		return receipt, nil
	}
	event, found, err := s.holdEndRecord(ctx, r, cycleNotice(r, c))
	if err != nil || !found {
		return receipt, err
	}
	if err := json.Unmarshal(event.Event.Data, &receipt); err != nil {
		return model.HoldEnd{}, err
	}
	if !stateport.HoldEndMatches(c, receipt, r.Origin.NativeUID()) || receipt.RunID != r.ID {
		return model.HoldEnd{}, nil
	}
	return receipt, nil
}

func (s *Service) resolveCycleEnding(ctx context.Context, r stateport.Run, c model.AssistCycle, record model.HoldRecord) (model.AssistCycle, error) {
	var receipt model.HoldEnd
	if record.ResumedAt != nil || c.Outcome != "open" {
		var err error
		receipt, err = s.cycleEndReceipt(ctx, r, c)
		if err != nil {
			return c, err
		}
	}
	return applyCycleEnding(c, record, receipt), nil
}

func applyCycleEnding(c model.AssistCycle, record model.HoldRecord, receipt model.HoldEnd) model.AssistCycle {
	end := cmp.Or(stateport.HoldEnding(c.Outcome, receipt, record.ReleaseAcknowledged), stateport.PendingResume(c, record.Dispatched))
	receiptOutcome := stateport.HoldReceiptOutcome(receipt)
	switch {
	case end == string(stepmodel.StepFailed):
		c.Cause, c.Exit, c.FinishedAt = receipt.Reason, receipt.ExitCode, &receipt.At
	case end == stepmodel.HoldResumed:
		c.Cause, c.FinishedAt = "", nil
	case end == stepmodel.HoldReleased:
		c.Cause = cmp.Or(record.ReleaseReason, record.ReleaseCategory, receipt.Reason, receipt.Category, c.Cause)
	case receiptOutcome == stepmodel.HoldExpired || receiptOutcome == stepmodel.HoldCancelled:
		c.Cause, c.FinishedAt = "", &receipt.At
		if receiptOutcome == stepmodel.HoldExpired && stepmodel.HoldExpiryReason(receipt.Reason) {
			c.Cause = receipt.Reason
		}
	case end == "" && c.Outcome == "abandoned":
		c.Outcome, c.Cause, c.FinishedAt = "open", "", nil
	default:
		c.Cause = lastAnswerCause(c, record)
	}
	c.Outcome = cmp.Or(end, c.Outcome)
	return c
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
