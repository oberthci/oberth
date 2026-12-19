package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRepairHistoryUsesEventTimes(t *testing.T) {
	f := savedStatsEvidence()
	at := *f.Run.StartedAt
	minute := func(n int) time.Time { return at.Add(time.Duration(n) * time.Minute) }
	f.Run.CreatedAt, f.Run.Ref, f.Run.Origin.Assisted = at, "refs/heads/work", true
	f.Run.FinishedAt = new(minute(60))
	f.Audits[0].HeldSince = minute(30)
	f.Cycles[0].FinishedAt = new(minute(55))
	clean := func(id string, start, end int, status stepmodel.RunStatus) AssistStatsRun {
		return AssistStatsRun{Run: Run{RunSummary: stepmodel.RunSummary{
			ID: id, Repo: f.Run.Repo, Ref: f.Run.Ref, Status: status,
			CreatedAt: minute(start), FinishedAt: new(minute(end)),
		}}}
	}
	early := clean("before-red", 5, 15, stepmodel.RunPassed)
	overlap := clean("before-completion", 20, 52, stepmodel.RunFailed)
	later := clean("after-repair", 45, 70, stepmodel.RunFailed)
	slower := clean("finishes-last", 40, 80, stepmodel.RunPassed)
	green := clean("before-resume", 10, 35, stepmodel.RunPassed)
	for _, test := range []struct {
		name, next          string
		runs                []AssistStatsRun
		open, with, without int
		median              float64
	}{
		{"early pass leaves episode open", later.Run.ID, []AssistStatsRun{early, overlap, later}, 1, 0, 0, 0},
		{"first completed clean result", later.Run.ID, []AssistStatsRun{slower, overlap, later}, 0, 1, 0, 50},
		{"resume after green", "", []AssistStatsRun{green, overlap}, 1, 0, 1, 5},
		{"completion after green", "", []AssistStatsRun{clean("during-resume", 10, 52, stepmodel.RunPassed)}, 0, 0, 1, 22},
	} {
		t.Run(test.name, func(t *testing.T) {
			facts := append([]AssistStatsRun{f}, test.runs...)
			a := NewAssistStatsAccumulator(AssistStatsFilter{Until: minute(120)})
			if _, err := a.Add(t.Context(), facts); err != nil {
				t.Fatal(err)
			}
			var out model.AssistStats
			a.AddHistory(&out)
			r := out.RedToGreen
			if r.Open != test.open || r.WithResume.Episodes != test.with || r.WithoutResume.Episodes != test.without {
				t.Fatalf("red-to-green groups = %+v", r)
			}
			if test.with+test.without > 0 {
				assertRedToGreenSample(t, r.All, 1, test.median)
			}
			if len(out.RepairedRuns) != 1 {
				t.Fatal(out.RepairedRuns)
			}
			row := out.RepairedRuns[0]
			if row.NextCleanRunID != test.next || (test.next == "") != (row.NextCleanRunPassed == nil) ||
				row.NextCleanRunPassed != nil && *row.NextCleanRunPassed {
				t.Fatalf("next clean result = %+v, want %q (failed if present)", row, test.next)
			}
		})
	}
}

func TestFromStepVelocityUsesHeldHistory(t *testing.T) {
	f := savedStatsEvidence()
	held := f.Nodes[0]
	held.Status = stepmodel.StepFailed
	f.Nodes[0] = NextNodeAttempt(held, 2, 1)
	f.Nodes[0].PodUID = "fresh-pod"
	f.Nodes[0].StartedAt = new(f.Cycles[0].StartedAt.Add(time.Minute))
	f.Audits[0].FromStep = "gen"
	f.Audits[0].HeldSince = f.Run.StartedAt.Add(30 * time.Minute)
	got, _ := aggregateStats(t, []AssistStatsRun{f})
	if got.Resumes != 1 || got.ResumedPassedRuns != 1 || got.StepsContinued != 1 || got.HoldToResumeSamples != 1 || got.HoldToResumeSeconds == nil || *got.HoldToResumeSeconds != 1200 || got.ResumesByFromStep["gen"] != 1 {
		t.Fatal("upstream retry lost held-cycle velocity", got)
	}
}
