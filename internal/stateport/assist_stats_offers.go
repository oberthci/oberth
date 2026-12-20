package stateport

import (
	"cmp"
	"context"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// recordedHolds is the union for offer accounting only. Receipts confer no
// pickup, intervention, patch, timing or retention semantics on a run.
func (f AssistStatsRun) recordedHolds(ctx context.Context) ([]model.AssistCycle, error) {
	holds := map[statsCycleKey]model.AssistCycle{}
	for _, a := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c, ok := a.offeredHold()
		if !ok {
			continue
		}
		key := statsKey(c)
		if old, exists := holds[key]; !exists || !HoldOfferRecorded(old.Outcome, c.Outcome) {
			holds[key] = c
		}
	}
	// An actual cycle supplies action outcomes when both describe the same hold.
	for _, c := range f.Cycles {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		holds[statsKey(c)] = c
	}
	out := make([]model.AssistCycle, 0, len(holds))
	for _, c := range holds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, nil
}

func (a AssistStatsAudit) offeredHold() (model.AssistCycle, bool) {
	if a.Cycle == nil {
		return model.AssistCycle{}, false
	}
	c := model.AssistCycle{Step: a.Step, NodeID: a.NodeID, PodUID: a.PodUID, NativeUID: a.Cycle.NativeUID, Generation: a.Cycle.Generation}
	if a.Kind == "offer" {
		c.Outcome, c.Cause = a.Cycle.Outcome, a.Cycle.Cause
		return c, true
	}
	// A completed release proves a live hold even if observation is late.
	return c, a.Cycle.Operation == "abandon_ack" && a.RefusalReason == ""
}

func (a *assistAccumulator) offers(ctx context.Context, f AssistStatsRun, holds []model.AssistCycle, receipts holdEndReceipts) error {
	activity, err := statsHoldActivity(ctx, f.Audits)
	if err != nil {
		return err
	}
	cancelled, err := f.cancelledHolds(ctx, receipts)
	if err != nil {
		return err
	}
	a.counts.CancelledWhileHeld += len(cancelled)
	for _, reason := range cancelled {
		if reason == "run superseded" {
			a.counts.SupersededWhileHeld++
		}
	}
	for _, c := range holds {
		if err := ctx.Err(); err != nil {
			return err
		}
		a.counts.HoldsOffered++
		key := statsKey(c)
		value := activity[key]
		outcome := receipts.counted(c)
		reason := unpickedHoldReason(outcome)
		if outcome == string(stepmodel.StepFailed) {
			reason = receipts.matchingEnd(c).Reason
		}
		a.offerPickup(c, value, cmp.Or(cancelled[key], reason))
		if outcome == stepmodel.HoldExpired {
			a.counts.ExpiredHolds++
			reason := c.Cause
			if end := receipts.matchingEnd(c); stepmodel.HoldEndOutcome(end.Outcome) == stepmodel.HoldExpired {
				reason = end.Reason
			}
			if !stepmodel.HoldExpiryReason(reason) {
				reason = "unknown"
			}
			a.expiredReasons[reason]++
		}
	}
	return nil
}

type holdActivity struct{ picked, told, worked, submitted bool }

func statsHoldActivity(ctx context.Context, audits []AssistStatsAudit) (map[statsCycleKey]holdActivity, error) {
	activity := map[statsCycleKey]holdActivity{}
	for _, v := range audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if v.Cycle == nil {
			continue
		}
		key := v.key()
		value := activity[key]
		if v.RefusalReason == "" {
			value.picked = value.picked || pickupOperation(v.Cycle)
			value.told = value.told || v.Cycle.Operation == "told"
		}
		wide, narrow := repairAttempt(v)
		value.worked = value.worked || wide
		value.submitted = value.submitted || narrow
		activity[key] = value
	}
	return activity, nil
}

func (f AssistStatsRun) cancelledHolds(ctx context.Context, receipts holdEndReceipts) (map[statsCycleKey]string, error) {
	out := map[statsCycleKey]string{}
	for _, v := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if v.Kind != "offer" || v.Cycle == nil || stepmodel.HoldEndOutcome(v.Cycle.Outcome) != stepmodel.HoldCancelled {
			continue
		}
		reason := stepmodel.HoldCancelled
		if v.SupersededBy != "" {
			reason = "run superseded"
		}
		c := model.AssistCycle{Step: v.Step, NodeID: v.NodeID, PodUID: v.PodUID, NativeUID: v.Cycle.NativeUID, Generation: v.Cycle.Generation, Outcome: v.Cycle.Outcome}
		if receipts.outcome(c) == stepmodel.HoldCancelled {
			out[v.key()] = reason
		}
	}
	return out, nil
}

func unpickedHoldReason(end string) string {
	switch end {
	case stepmodel.HoldExpired, stepmodel.HoldCancelled, stepmodel.HoldReleased:
		return end
	}
	return "outcome unknown"
}

func pickupOperation(c *AssistCycleChange) bool {
	if c == nil {
		return false
	}
	switch c.Operation {
	case "claim", "pickup", "looked", "exec", "resume":
		return true
	case "checkpoint":
		return c.Patch != nil && c.Patch.State == "sealed"
	}
	return false
}

// A bound refused resume still records that a repair was submitted.
func repairAttempt(v AssistStatsAudit) (wide, narrow bool) {
	switch v.Cycle.Operation {
	case "resume_refused":
		return false, true
	case "exec":
		return v.RefusalReason == "", false
	case "resume":
		return v.RefusalReason == "", true
	case "checkpoint":
		hasPatch := v.Cycle.Patch != nil
		return hasPatch && v.Cycle.Patch.State == "sealed", hasPatch
	}
	return false, false
}

func (a *assistAccumulator) offerPickup(c model.AssistCycle, activity holdActivity, reason string) {
	if activity.submitted {
		a.counts.HoldsWithPatchOrResume++
	}
	if activity.worked {
		a.counts.HoldsWithExecPatchOrResume++
	}
	if activity.picked || c.Actor != "" {
		a.counts.HoldsOpened++
		if !activity.worked && !activity.submitted {
			a.counts.HoldsOnlyOpened++
		}
	} else {
		a.counts.HoldsNotOpened++
		if activity.told {
			a.counts.HoldsNotOpenedTold++
		} else {
			a.counts.HoldsNotOpenedUntold++
		}
		a.notPickedUp[reason]++
	}
}
