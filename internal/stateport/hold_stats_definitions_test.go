package stateport

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldStatsUsesHoldStartsAndCountsEachRunOnce(t *testing.T) {
	f := savedStatsEvidence()
	start := *f.Run.StartedAt
	second := f.Cycles[0]
	second.Generation++
	f.Cycles = append(f.Cycles, second)
	secondResume := f.Audits[0]
	secondResume.Cycle = new(*secondResume.Cycle)
	secondResume.Cycle.Generation++
	f.Audits = append(f.Audits, secondResume)
	for i, audit := range f.Audits {
		f.Audits[i].HeldSince = time.Time{}
		offer := audit
		offer.Kind = "offer"
		offer.Cycle = new(*audit.Cycle)
		offer.Cycle.Operation = "offer"
		offer.HeldSince = start.Add(time.Duration(10+10*i) * time.Minute)
		f.Audits = append(f.Audits, offer)
	}
	got, _ := aggregateStats(t, []AssistStatsRun{f})
	if got.HoldToResumeSeconds == nil || *got.HoldToResumeSeconds != 35*60 {
		t.Errorf("hold to resume should start at the offer: %+v", got)
	}
	if got.MinutesNotRepeated == nil || *got.MinutesNotRepeated != 20 || got.MinutesNotRepeatedSamples != 1 {
		t.Errorf("elapsed minutes should use the largest observation once per run: %+v", got)
	}
}

func TestHoldStatsStoredDefinitionsAndPlantedGeneration(t *testing.T) {
	f := markedStatsEvidence()
	var all AssistStatsAccumulator
	if _, err := all.Add(t.Context(), []AssistStatsRun{f}); err != nil {
		t.Fatal(err)
	}
	got, _ := all.Result()
	if c := countsFromTotals(got); !reflect.DeepEqual(c, model.HoldCounts{Offered: 7, Opened: 5, ExecPatchOrResume: 4, PatchOrResume: 4, Resumed: 3, Passed: 3}) {
		t.Fatal("stored offer, look, exec, refusal and resume semantics", c)
	}
	if got.PassesWithNewPatch != 1 || got.PassesWithUnchangedPatch != 1 || got.PassesWithoutPatch != 1 {
		t.Fatal("patch digest split", got)
	}
	assertStatsPlantedExclusion(t, f)
	counts, err := RunHoldCounts(t.Context(), f)
	counts.StepEnds = nil
	if err != nil || !reflect.DeepEqual(counts, countsFromTotals(got)) {
		t.Fatal("run_get disagrees with unfiltered stats", counts, err)
	}
}

func markedStatsEvidence() AssistStatsRun {
	f := savedStatsEvidence()
	base := f.Cycles[0]
	f.Cycles, f.Audits = nil, nil
	agent := &model.HoldParticipant{Actor: "operator", Label: "repair", ClientName: "example-client"}
	for i, op := range []string{"offer", "looked", "exec", "resume_refused", "resume", "resume", "resume"} {
		c := base
		c.Generation = int64(i + 1)
		c.Outcome = "open"
		a := HoldAudit{Kind: "offer", Step: c.Step, NodeID: c.NodeID, PodUID: c.PodUID, HeldSince: c.StartedAt,
			Cycle: &AssistCycleChange{Operation: "offer", NativeUID: c.NativeUID, Generation: c.Generation}}
		f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: a, At: c.StartedAt})
		if op != "offer" {
			a.Kind, a.Participant = "cycle", agent
			a.Cycle = new(*a.Cycle)
			a.Cycle.Operation = op
			if op == "resume_refused" {
				a.RefusalReason = "hold changed"
			}
			f.Audits = append(f.Audits, AssistStatsAudit{HoldAudit: a, At: c.StartedAt.Add(time.Duration(i+1) * time.Second)})
		}
		if op == "resume" {
			c.Outcome = "passed"
			if i > 4 {
				c.Patch = model.AssistPatch{State: "sealed", Digest: "example"}
			}
			f.Cycles = append(f.Cycles, c)
		}
	}
	m := f.Audits[len(f.Audits)-1]
	m.Planted, m.Cycle = true, new(*m.Cycle)
	m.Cycle.Operation = "claim"
	f.Audits = append(f.Audits, m)
	f.Run.CreatedAt = *f.Run.StartedAt
	return f
}

func assertStatsPlantedExclusion(t *testing.T, f AssistStatsRun) {
	t.Helper()
	only := NewAssistStatsAccumulator(AssistStatsFilter{RunID: f.Run.ID, ExcludePlanted: true})
	if _, err := only.Add(t.Context(), []AssistStatsRun{f}); err != nil {
		t.Fatal(err)
	}
	c, _ := only.Result()
	var out model.AssistStats
	only.AddHistory(&out)
	if got := [5]int{c.PlantedHoldsExcluded, c.HoldsOffered, c.HoldsPassed, len(out.Holds), len(c.Agents)}; got != [5]int{1, 6, 2, 6, 1} {
		t.Fatal("mark excluded another generation or retained the planted one", c, out.Holds)
	}
	if label := c.Agents[0]; label != (model.AssistAgentCount{Agent: "repair", Actor: "operator", Opened: 4, RepairTried: 3, PatchOrResumeTried: 3, Resumed: 2, Passed: 2}) {
		t.Fatal("label credit", label)
	}
}

func countsFromTotals(c model.AssistStatsCounts) model.HoldCounts {
	return model.HoldCounts{Offered: c.HoldsOffered, Opened: c.HoldsOpened, ExecPatchOrResume: c.HoldsWithExecPatchOrResume, PatchOrResume: c.HoldsWithPatchOrResume, Resumed: c.HoldsResumed, Passed: c.HoldsPassed, Failed: c.HoldsFailed}
}

func TestHoldStatsRedToGreenAndNextCleanRun(t *testing.T) {
	f := savedStatsEvidence()
	at := f.Run.StartedAt.Add(-time.Hour)
	f.Run.CreatedAt, f.Run.Ref = at, "refs/heads/land/42-trial"
	f.Run.FinishedAt = new(at.Add(2 * time.Hour))
	f.Audits[0].HeldSince = at.Add(75 * time.Minute)
	f.Run.Origin.Assisted = true
	clean := func(id, ref string, minute int, status stepmodel.RunStatus) AssistStatsRun {
		end := at.Add(time.Duration(minute) * time.Minute)
		return AssistStatsRun{Run: Run{RunSummary: stepmodel.RunSummary{
			ID: id, Repo: f.Run.Repo, Ref: ref, CreatedAt: end.Add(-time.Minute), FinishedAt: &end, Status: status,
		}}}
	}
	facts := []AssistStatsRun{
		clean("open", "refs/heads/fix/1-example", 170, stepmodel.RunFailed),
		clean("green", "refs/heads/land/42", 160, stepmodel.RunPassed),
		clean("other-green", "refs/heads/land/43", 155, stepmodel.RunPassed),
		clean("next-clean", "refs/heads/land/42", 150, stepmodel.RunFailed),
		clean("other-red", "refs/heads/land/43", 130, stepmodel.RunFailed),
		f,
	}
	agg := NewAssistStatsAccumulator(AssistStatsFilter{Until: at.Add(3 * time.Hour)})
	if _, err := agg.Add(t.Context(), facts); err != nil {
		t.Fatal(err)
	}
	var out model.AssistStats
	agg.AddHistory(&out)
	r := out.RedToGreen
	if r.Open != 1 {
		t.Fatal(r)
	}
	assertRedToGreenSample(t, r.WithResume, 1, 85)
	assertRedToGreenSample(t, r.WithoutResume, 1, 25)
	assertRedToGreenSample(t, r.All, 2, 55)
	repaired := out.RepairedRuns
	if len(repaired) != 1 || repaired[0].RunID != f.Run.ID || repaired[0].NextCleanRunID != "next-clean" ||
		repaired[0].NextCleanRunPassed == nil || *repaired[0].NextCleanRunPassed || repaired[0].RebuildsAvoided != nil {
		t.Fatal(repaired)
	}
}

func assertRedToGreenSample(t *testing.T, group model.RedToGreenGroup, episodes int, minutes float64) {
	t.Helper()
	if group.Episodes != episodes || group.MedianMinutes == nil || *group.MedianMinutes != minutes {
		t.Fatal(group)
	}
}

func TestHoldStatsPlantedHoldKeepsOtherFailureOnLine(t *testing.T) {
	f := savedStatsEvidence()
	f.Run.CreatedAt = *f.Run.StartedAt
	f.Run.Ref = "refs/heads/fix/1-example"
	f.Run.Status = stepmodel.RunFailed
	f.Run.FinishedAt = new(f.Run.CreatedAt.Add(time.Hour))
	a := f.Audits[0]
	a.Planted, a.Step = true, f.Cycles[0].Step
	f.Audits = append(f.Audits, a)
	f.Run.Steps = []stepmodel.RunStep{{Path: "separate-failure", Status: stepmodel.StepFailed}}
	agg := NewAssistStatsAccumulator(AssistStatsFilter{ExcludePlanted: true, Until: f.Run.FinishedAt.Add(time.Hour)})
	if _, err := agg.Add(t.Context(), []AssistStatsRun{f}); err != nil {
		t.Fatal(err)
	}
	var out model.AssistStats
	agg.AddHistory(&out)
	if out.RedToGreen.Open != 1 {
		t.Fatal("unheld sibling failure disappeared with planted hold", out.RedToGreen)
	}
}
