package stateport

import (
	"cmp"
	"context"
	"slices"
)

// CancelHoldOffers snapshots recorded open holds before cancellation closes cycles.
// A resume intent ends the held interval even before its native result arrives.
func CancelHoldOffers(ctx context.Context, f AssistStatsRun) ([]HoldAudit, error) {
	holds, err := f.recordedHolds(ctx)
	if err != nil {
		return nil, err
	}
	closed, err := cancelClosedHolds(ctx, f.Audits)
	if err != nil {
		return nil, err
	}
	latest := map[[3]string]int64{}
	for _, c := range holds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		key := [3]string{c.NodeID, c.PodUID, c.NativeUID}
		latest[key] = max(latest[key], c.Generation)
	}
	out := []HoldAudit{}
	for _, c := range holds {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if closed[statsKey(c)] || c.Outcome != "" && c.Outcome != "open" || latest[[3]string{c.NodeID, c.PodUID, c.NativeUID}] != c.Generation {
			continue
		}
		out = append(out, HoldAudit{Kind: "offer", Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation, Outcome: "canceled"}})
	}
	slices.SortFunc(out, func(a, b HoldAudit) int {
		return cmp.Or(cmp.Compare(a.NodeID, b.NodeID), cmp.Compare(a.PodUID, b.PodUID), cmp.Compare(a.Cycle.NativeUID, b.Cycle.NativeUID), cmp.Compare(a.Cycle.Generation, b.Cycle.Generation))
	})
	return out, nil
}

func cancelClosedHolds(ctx context.Context, audits []AssistStatsAudit) (map[statsCycleKey]bool, error) {
	closed := map[statsCycleKey]bool{}
	for _, a := range audits {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if a.Cycle == nil {
			continue
		}
		if a.Cycle.Operation == "resume" || a.Cycle.Operation == "abandon" || a.Kind == "offer" && a.Cycle.Outcome != "" {
			closed[statsCycleKey{a.NodeID, a.PodUID, a.Cycle.NativeUID, a.Cycle.Generation}] = true
		}
	}
	return closed, nil
}
