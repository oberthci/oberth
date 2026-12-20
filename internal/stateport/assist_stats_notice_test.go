package stateport

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

func TestUnopenedHoldNoticeReceiptsUseExactBinding(t *testing.T) {
	for _, variant := range []string{"none", "told", "duplicate", "node", "pod", "native", "generation", "looked", "refused", "picked"} {
		t.Run(variant, func(t *testing.T) {
			f := savedStatsEvidence()
			f.Cycles[0].Actor = ""
			f.Audits = nil
			c := f.Cycles[0]
			a := AssistStatsAudit{HoldAudit: HoldAudit{NodeID: c.NodeID, PodUID: c.PodUID, Cycle: &AssistCycleChange{Operation: "told", NativeUID: c.NativeUID, Generation: c.Generation}}}
			varyNoticeBinding(&a, variant)
			if variant == "picked" {
				f.Cycles[0].Actor = "worker"
			}
			if variant != "none" {
				f.Audits = append(f.Audits, a)
			}
			if variant == "duplicate" {
				f.Audits = append(f.Audits, a)
			}
			counts, repos := aggregateStats(t, []AssistStatsRun{f})
			told, untold := 0, 1
			if variant == "told" || variant == "duplicate" {
				told, untold = 1, 0
			}
			if variant == "picked" || variant == "looked" {
				told, untold = 0, 0
			}
			assertNoticeSplit(t, []model.AssistStatsCounts{counts, repos[0].AssistStatsCounts}, told, untold)
		})
	}
}

func assertNoticeSplit(t *testing.T, counts []model.AssistStatsCounts, told, untold int) {
	t.Helper()
	for _, value := range counts {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err = json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		if wire["holds_not_picked_up_told"] != float64(told) || wire["holds_not_picked_up_untold"] != float64(untold) || value.HoldsNotPickedUp != told+untold {
			t.Fatalf("notice split lost or crossed hold binding: %s", raw)
		}
	}
}

func varyNoticeBinding(a *AssistStatsAudit, variant string) {
	switch variant {
	case "node":
		a.NodeID += "-other"
	case "pod":
		a.PodUID += "-other"
	case "native":
		a.Cycle.NativeUID += "-other"
	case "generation":
		a.Cycle.Generation++
	case "looked":
		a.Cycle.Operation = "looked"
	case "refused":
		a.RefusalReason = "hold changed"
	case "picked":
		// Pickup is set on the cycle by the calling test.
	}
}
