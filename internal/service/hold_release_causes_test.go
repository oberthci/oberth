package service_test

import (
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestReleasedHoldCausesAcrossCategories(t *testing.T) {
	for _, tc := range []struct{ category, reason, want string }{
		{"needs-design", "", "released: needs design"},
		{"outside-container", "", "released: cannot be fixed in a hold"},
		{"refused", "", "refused"},
		{"logs", "", "released: logs"},
		{"deadline", "", "released: deadline"},
		{"guidance", "", "released: guidance"},
		{"infra", "", "released: infra"},
		{"go-on", "", "released: go-on"},
		{"other", "fixture dependency missing", "released: fixture dependency missing"},
	} {
		t.Run(tc.category, func(t *testing.T) {
			f, _, h := endingFixture(t)
			if err := releaseEnding(t, f, apicontract.RunHoldReleaseArgs{ID: runID, Step: h.Step, Category: tc.category, Reason: tc.reason}); err != nil {
				t.Fatal(err)
			}
			call, err := f.s.PrepareRunHoldStats(t.Context(), workerCaller(), apicontract.RunHoldStatsArgs{Run: runID, View: "full"})
			stats, err := execute(t.Context(), call, err)
			if err != nil {
				t.Fatal(err)
			}
			if len(stats.Holds) != 1 || stats.Holds[0].Outcome != "released" || stats.Holds[0].Cause != tc.want {
				t.Fatalf("want %q got %+v", tc.want, stats.Holds)
			}
			equalHoldGaps(t, stats.Totals.OutcomeCauses, []model.AssistReasonCount{{Reason: tc.want, Count: 1}})
			get, err := f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
			run, err := execute(t.Context(), get, err)
			if err != nil || run.HoldCounts == nil {
				t.Fatal(run, err)
			}
			c := run.HoldCounts
			s := stats.Totals
			equalHoldGaps(t, []int{c.Offered, c.Opened, c.Resumed, c.Passed, c.Failed, c.ExecPatchOrResume, c.PatchOrResume}, []int{s.HoldsOffered, s.HoldsOpened, s.HoldsResumed, s.HoldsPassed, s.HoldsFailed, s.HoldsWithExecPatchOrResume, s.HoldsWithPatchOrResume})
		})
	}
}
