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
		if a.Kind != "offer" || a.Cycle == nil {
			continue
		}
		c := model.AssistCycle{Step: a.Step, NodeID: a.NodeID, PodUID: a.PodUID, NativeUID: a.Cycle.NativeUID, Generation: a.Cycle.Generation, Outcome: a.Cycle.Outcome, Cause: a.Cycle.Cause}
		key := statsKey(c)
		if old, ok := holds[key]; !ok || !HoldOfferRecorded(old.Outcome, c.Outcome) {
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
		if stepmodel.HoldEndOutcome(c.Outcome) == stepmodel.HoldExpired {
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

type holdActivity struct{ picked, told, worked, released bool }

func statsHoldActivity(ctx context.Context, audits []AssistStatsAudit) (map[statsCycleKey]holdActivity, error) {
	activity := map[statsCycleKey]holdActivity{}
	for _, v := range audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		c := v.Cycle
		if v.RefusalReason != "" || c == nil {
			continue
		}
		key := statsCycleKey{v.NodeID, v.PodUID, c.NativeUID, c.Generation}
		value := activity[key]
		opened := pickupOperation(c)
		value.picked = value.picked || opened
		switch c.Operation {
		case "told":
			value.told = true
		case "abandon_ack":
			value.released = true
		case "exec", "resume":
			value.worked = true
		case "checkpoint":
			value.worked = value.worked || opened
		}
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
		if v.Kind != "offer" || v.Cycle == nil || stepmodel.HoldEndOutcome(v.Cycle.Outcome) != stepmodel.HoldCancelled {
			continue
		}
		reason := stepmodel.HoldCancelled
		if v.SupersededBy != "" {
			reason = "run superseded"
		}
		out[statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}] = reason
	}
	return out, nil
}

func unpickedHoldReason(c model.AssistCycle) string {
	switch end := stepmodel.HoldEndOutcome(c.Outcome); end {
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
	case "claim", "pickup", "exec", "resume":
		return true
	case "checkpoint":
		return c.Patch != nil && c.Patch.State == "sealed"
	}
	return false
}

func (a *assistAccumulator) offerPickup(c model.AssistCycle, activity holdActivity, cancellation string) {
	if activity.picked || c.Actor != "" {
		a.counts.HoldsOpened++
		if activity.worked {
			a.counts.HoldsWithExecPatchOrResume++
		} else {
			a.counts.HoldsOnlyOpened++
		}
	} else {
		a.counts.HoldsNotOpened++
		if activity.told {
			a.counts.HoldsNotOpenedTold++
		} else {
			a.counts.HoldsNotOpenedUntold++
		}
		reason := unpickedHoldReason(c)
		if activity.released {
			reason = stepmodel.HoldReleased
		}
		if cancellation != "" {
			reason = cancellation
		}
		a.notPickedUp[reason]++
	}
}
