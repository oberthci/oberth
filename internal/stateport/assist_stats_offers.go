package stateport

import (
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

func (a *assistAccumulator) offers(ctx context.Context, f AssistStatsRun, holds []model.AssistCycle) error {
	activity, err := statsHoldActivity(ctx, f.Audits)
	if err != nil {
		return err
	}
	cancelled, err := f.cancelledHolds(ctx)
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
		a.offerPickup(c, activity[statsKey(c)], cancelled[statsKey(c)])
		if c.Outcome == "expired" {
			a.counts.ExpiredHolds++
			reason := c.Cause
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

func (f AssistStatsRun) cancelledHolds(ctx context.Context) (map[statsCycleKey]string, error) {
	out := map[statsCycleKey]string{}
	for _, v := range f.Audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if v.Kind != "offer" || v.Cycle == nil || v.Cycle.Outcome != "canceled" {
			continue
		}
		reason := "run cancelled"
		if v.SupersededBy != "" {
			reason = "run superseded"
		}
		out[statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}] = reason
	}
	return out, nil
}

func unpickedHoldReason(c model.AssistCycle) string {
	switch c.Outcome {
	case "expired":
		return "expired"
	case "canceled":
		return "run cancelled"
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

func (a *assistAccumulator) offerPickup(c model.AssistCycle, activity holdActivity, cancellation string) {
	if activity.submitted {
		a.counts.HoldsWithPatchOrResume++
	}
	if activity.worked {
		a.counts.HoldsWithExecPatchOrResume++
	}
	if activity.picked || c.Actor != "" {
		a.counts.HoldsPickedUp++
		if !activity.worked && !activity.submitted {
			a.counts.HoldsOnlyOpened++
		}
	} else {
		a.counts.HoldsNotPickedUp++
		if activity.told {
			a.counts.HoldsNotPickedUpTold++
		} else {
			a.counts.HoldsNotPickedUpUntold++
		}
		reason := unpickedHoldReason(c)
		if cancellation != "" {
			reason = cancellation
		}
		a.notPickedUp[reason]++
	}
}
