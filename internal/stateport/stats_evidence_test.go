package stateport

import (
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestExcludedPlantedPatchStillEstablishesPriorDigest(t *testing.T) {
	f := markedStatsEvidence()
	f.Audits[len(f.Audits)-1].Cycle.Generation = 6
	agg := NewAssistStatsAccumulator(AssistStatsFilter{RunID: f.Run.ID, ExcludePlanted: true})
	if _, err := agg.Add(t.Context(), []AssistStatsRun{f}); err != nil {
		t.Fatal(err)
	}
	c, _ := agg.Result()
	var out model.AssistStats
	agg.AddHistory(&out)
	if c.PassesWithUnchangedPatch != 1 || c.PassesWithNewPatch != 0 || c.PlantedHoldsExcluded != 1 ||
		len(out.Holds) != 6 || slices.ContainsFunc(out.Holds, func(row model.AssistStatsHold) bool { return row.Generation == 6 }) {
		t.Fatalf("excluded generation lost its patch lineage or retained credit: totals=%+v rows=%+v", c, out.Holds)
	}
}
func TestCleanRunBeforeRedDoesNotCloseEpisode(t *testing.T) {
	at := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)
	run := func(id string, created, finished int, status stepmodel.RunStatus) AssistStatsRun {
		return AssistStatsRun{Run: Run{RunSummary: stepmodel.RunSummary{ID: id, Repo: "origin/team/repo", Ref: "refs/heads/work", Status: status, CreatedAt: at.Add(time.Duration(created) * time.Minute), FinishedAt: new(at.Add(time.Duration(finished) * time.Minute))}}}
	}
	facts := []AssistStatsRun{run("red", 0, 30, stepmodel.RunFailed), run("early", 5, 15, stepmodel.RunPassed), run("green", 40, 60, stepmodel.RunPassed)}
	for count, wantOpen := range map[int]int{2: 1, 3: 0} {
		agg := NewAssistStatsAccumulator(AssistStatsFilter{Until: at.Add(2 * time.Hour)})
		if _, err := agg.Add(t.Context(), facts[:count]); err != nil {
			t.Fatal(err)
		}
		var out model.AssistStats
		agg.AddHistory(&out)
		got := out.RedToGreen
		if got.Open != wantOpen || got.All.Episodes != 1-wantOpen ||
			(wantOpen == 0 && (got.All.MedianMinutes == nil || *got.All.MedianMinutes != 30)) {
			t.Errorf("%d runs: got %+v, want %d open and a 30-minute sample if closed", count, got, wantOpen)
		}
	}
}

func TestHoldStatsFixedOutcomeCauses(t *testing.T) {
	for _, test := range []struct {
		outcome, operation, category, want string
	}{
		{"passed", "resume", "", "flake resumed"},
		{"failed", "resume", "", "resumed step failed"},
		{"abandoned", "abandon_ack", "needs-design", "released: needs design"},
		{"abandoned", "abandon_ack", "outside-container", "released: cannot be fixed in a hold"},
		{"abandoned", "abandon_ack", "refused", "refused"},
		{"expired", "claim", "", "expired claimed"},
		{"expired", "offer", "", "expired unclaimed"},
		{"canceled", "offer", "", "run cancelled"},
		{"lost", "offer", "", "hold lost"},
		{"unknown", "resume_refused", "", "refused"},
		{"unknown", "offer", "", "unknown"},
	} {
		t.Run(test.outcome+"/"+test.want, func(t *testing.T) {
			f := savedStatsEvidence()
			f.Cycles[0].Outcome = test.outcome
			a := &f.Audits[0]
			a.Cycle.Operation, a.Category = test.operation, test.category
			a.Flake = test.operation == "resume"
			if test.operation == "resume_refused" {
				a.RefusalReason = "hold changed"
			}
			out := statsForRun(t, f)
			if len(out.Holds) != 1 || out.Holds[0].Cause != test.want {
				t.Fatal("wrong fixed cause", out.Holds)
			}
			if want := (model.AssistReasonCount{Reason: test.want, Count: 1}); !slices.Equal(out.Totals.OutcomeCauses, []model.AssistReasonCount{want}) {
				t.Fatal("totals disagree with the hold cause", out.Totals.OutcomeCauses)
			}
		})
	}
}

func TestHoldStatsUsesSameEndingForDetailsAndCounters(t *testing.T) {
	f := savedStatsEvidence()
	c := f.Cycles[0]
	f.Run.Origin.WorkflowUID = c.NativeUID
	f.Run.CreatedAt, f.Run.Ref = *f.Run.StartedAt, "refs/heads/example"
	f.HoldEnds = []model.HoldEnd{{HeldNotice: model.HeldNotice{
		RunID: f.Run.ID, Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation,
	}, Outcome: stepmodel.HoldExpired}}
	// The same generation has a stale pass in the cycle and an expiry receipt.
	out := statsForRun(t, f)
	counts, err := RunHoldCounts(t.Context(), f)
	if err != nil || counts.StepEnds[c.Step] != stepmodel.HoldExpired || counts.Passed != 0 ||
		out.Holds[0].Outcome != stepmodel.HoldExpired || out.Totals.HoldsPassed != 0 ||
		out.Totals.PassesWithoutPatch != 0 || out.Totals.ExpiredHolds != 1 || len(out.RepairedRuns) != 0 {
		t.Fatalf("run counts=%+v totals=%+v holds=%+v repaired=%+v err=%v", counts, out.Totals, out.Holds, out.RepairedRuns, err)
	}
}

func TestHoldStatsReleaseUsesFirstIntentAndRequiresCompletion(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles[0].Outcome = "abandoned"
	first := f.Audits[0]
	first.Cycle.Operation, first.Category, first.ID = "abandon", "needs-design", 1
	again := first
	again.Category, again.ID = "outside-container", 2
	f.Audits = []AssistStatsAudit{again, first}
	pending := statsForRun(t, f)
	if pending.Totals.ReleasedHolds != 0 || pending.Holds[0].Outcome == stepmodel.HoldReleased {
		t.Fatal("release intent counted as completion", pending.Holds)
	}
	ack := first
	ack.Cycle = new(*first.Cycle)
	ack.Cycle.Operation, ack.Category, ack.ID = "abandon_ack", "", 3
	f.Audits = append(f.Audits, ack)
	done := statsForRun(t, f)
	row := done.Holds[0]
	if done.Totals.ReleasedHolds != 1 || row.Outcome != stepmodel.HoldReleased || row.Cause != "released: needs design" || len(row.Actions) != 1 || row.Actions[0].Action != "release" ||
		!slices.Equal(done.Totals.ReleaseReasons, []model.AssistReasonCount{{Reason: "needs-design", Count: 1}}) {
		t.Fatal("totals or detail used a different release", row, done.Totals.ReleaseReasons)
	}
}

func statsForRun(t *testing.T, f AssistStatsRun) model.AssistStats {
	t.Helper()
	agg := NewAssistStatsAccumulator(AssistStatsFilter{RunID: f.Run.ID})
	if _, err := agg.Add(t.Context(), []AssistStatsRun{f}); err != nil {
		t.Fatal(err)
	}
	var out model.AssistStats
	out.Totals, out.Repositories = agg.Result()
	agg.AddHistory(&out)
	return out
}

func TestPendingReleaseWithoutOfferDoesNotCreateHold(t *testing.T) {
	f := savedStatsEvidence()
	f.Cycles = nil
	a := &f.Audits[0]
	a.Cycle.Operation = "abandon"
	out := statsForRun(t, f)
	counts, err := RunHoldCounts(t.Context(), f)
	if err != nil || !reflect.DeepEqual(counts, model.HoldCounts{}) || out.Totals.ReleasedHolds != 0 ||
		out.Totals.HoldsOffered != 0 || len(out.Holds) != 0 {
		t.Fatal("pending release created a hold", counts, out.Holds, err)
	}
}

func TestReleasedHoldCauseWithoutAuditCategoryUsesEnd(t *testing.T) {
	f := savedStatsEvidence()
	c := f.Cycles[0]
	f.Run.Origin.WorkflowUID = c.NativeUID
	f.Cycles[0].Outcome = "abandoned"
	f.Audits[0].Cycle.Operation = "offer"
	end := model.HoldEnd{HeldNotice: model.HeldNotice{RunID: f.Run.ID, Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, Generation: c.Generation}, Outcome: stepmodel.HoldReleased, Category: "go-on"}
	f.HoldEnds = []model.HoldEnd{end}
	if got := statsForRun(t, f); len(got.Holds) != 1 || got.Holds[0].Cause != "released: go-on" {
		t.Fatal(got.Holds)
	}
	f.HoldEnds = nil
	f.Audits[0].Cycle.Operation = "abandon_ack"
	if got := statsForRun(t, f); len(got.Holds) != 1 || got.Holds[0].Cause != "unknown" {
		t.Fatal("missing end invented a category", got.Holds)
	}
}
