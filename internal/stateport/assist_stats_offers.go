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
	picked, err := statsPickedUp(ctx, f.Audits)
	if err != nil {
		return err
	}
	attempts := statsRepairAttempts(f.Audits)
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
		a.offerPickup(c, picked[statsKey(c)], attempts[statsKey(c)], cancelled[statsKey(c)])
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

func statsPickedUp(ctx context.Context, audits []AssistStatsAudit) (map[statsCycleKey]bool, error) {
	picked := map[statsCycleKey]bool{}
	for _, v := range audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if v.RefusalReason == "" && pickupOperation(v.Cycle) {
			picked[statsCycleKey{v.NodeID, v.PodUID, v.Cycle.NativeUID, v.Cycle.Generation}] = true
		}
	}
	return picked, nil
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
	case "claim", "pickup", "exec", "resume":
		return true
	case "checkpoint":
		return c.Patch != nil && c.Patch.State == "sealed"
	}
	return false
}

func statsRepairAttempts(audits []AssistStatsAudit) map[statsCycleKey]bool {
	attempts := map[statsCycleKey]bool{}
	for _, a := range audits {
		c := a.Cycle
		if a.RefusalReason != "" || c == nil {
			continue
		}
		if c.Operation == "exec" || c.Operation == "resume" || c.Operation == "checkpoint" && c.Patch != nil && c.Patch.State == "sealed" {
			attempts[statsCycleKey{a.NodeID, a.PodUID, c.NativeUID, c.Generation}] = true
		}
	}
	return attempts
}

func (a *assistAccumulator) offerPickup(c model.AssistCycle, picked, attempt bool, cancellation string) {
	if picked || c.Actor != "" {
		a.counts.HoldsPickedUp++
		if attempt {
			a.counts.HoldsWithRepairAttempt++
		} else {
			a.counts.HoldsOnlyOpened++
		}
	} else {
		a.counts.HoldsNotPickedUp++
		reason := unpickedHoldReason(c)
		if cancellation != "" {
			reason = cancellation
		}
		a.notPickedUp[reason]++
	}
}
