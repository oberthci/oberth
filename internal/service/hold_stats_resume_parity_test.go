package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/model"
)

// Replay the same fixtures before and after the notice change. The counters
// come from run_hold_stats on a service backed by SQLite.
func TestResumedHoldStatisticsParity(t *testing.T) {
	for _, outcome := range []string{"passed", "failed", "expired", "lost", "unknown"} {
		t.Run(outcome, func(t *testing.T) {
			f, _, h := endingFixture(t)
			endHoldAction(t, f, h, "resumed")
			h.State, h.Actionable = outcome, false
			if outcome == "passed" || outcome == "failed" {
				h.Results = []model.HoldResult{{Generation: h.Generation, OperationID: "cycle-1", Outcome: outcome}}
				if outcome == "failed" {
					h.Results[0].ExitCode = 7
				}
			}
			if err := f.s.ObserveHold(t.Context(), h); err != nil {
				t.Fatal(err)
			}
			stats := readHoldTotals(t, f)
			t.Logf("resumed=%d passed=%d failed=%d continued=%d expired=%d", stats.HoldsResumed, stats.HoldsPassed, stats.HoldsFailed, stats.StepsContinued, stats.ExpiredHolds)
			wantCounts := map[string][3]int{"passed": {1, 0, 1}, "failed": {0, 1, 1}}
			if stats.HoldsResumed != 1 || [3]int{stats.HoldsPassed, stats.HoldsFailed, stats.StepsContinued} != wantCounts[outcome] || stats.ExpiredHolds != 0 {
				t.Fatal("hold statistics changed", stats)
			}
		})
	}
}
