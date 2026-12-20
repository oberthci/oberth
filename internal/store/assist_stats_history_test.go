package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsCleanPassBeforeRepairCompletion(t *testing.T) {
	s, r := statsFixture(t)
	now := testOptions().Clock()
	held := now.Add(-80 * time.Minute)
	statsAudit(t, s, r, stateport.AssistStatsAudit{At: held, HoldAudit: stateport.HoldAudit{
		Kind: "offer", Step: "build", NodeID: "build", PodUID: "pod-build", HeldSince: held,
		Cycle: &stateport.AssistCycleChange{Operation: "offer", NativeUID: r.Origin.NativeUID(), Generation: 1},
	}})
	cloneStatsRuns(t, s, r.ID, statsCloneBatch{1, now.Add(-40 * time.Minute)})

	// Both passing steps finish one minute before now. Move only the clean finish.
	for _, tt := range []struct {
		name       string
		finish     time.Time
		withResume int
		next       string
	}{
		{"before completion", now.Add(-5 * time.Minute), 0, ""},
		{"after completion", now, 1, "clone-1-1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin='{}',summary=json_set(summary,'$.finished_at',?) WHERE id='clone-1-1'`, tt.finish.Format(timestampFormat))
			requireOK(t, err)
			got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt, Until: now, RunID: r.ID})
			requireOK(t, err)
			history := got.RedToGreen
			if got.Partial || history.WithResume.Episodes != tt.withResume || history.WithoutResume.Episodes != 1-tt.withResume {
				t.Errorf("red-to-green = %+v, want %d with a passing resume", history, tt.withResume)
			}
			if history.All.MedianMinutes == nil || *history.All.MedianMinutes != tt.finish.Sub(held).Minutes() {
				t.Errorf("red-to-green = %+v, want %v minutes", history, tt.finish.Sub(held).Minutes())
			}
			assertStatsNextCleanPass(t, got.RepairedRuns, tt.next)
		})
	}

	one, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt, Until: now, RunID: r.ID, OnlyRun: true})
	requireOK(t, err)
	if one.Partial || one.Totals.WindowRunCount != 1 || one.RedToGreen.All.Episodes != 0 {
		t.Fatal("one-run selection included line history", one.RedToGreen, one.Totals.WindowRunCount)
	}
	assertStatsNextCleanPass(t, one.RepairedRuns, "")

	counts, err := s.HoldCounts(t.Context(), r.ID)
	requireOK(t, err)
	want := model.HoldCounts{Offered: 5, Opened: 5, ExecPatchOrResume: 3, PatchOrResume: 3, Resumed: 3, Passed: 2, Failed: 1,
		StepEnds: map[string]string{"build": stepmodel.HoldResumedPassed, "deploy": stepmodel.HoldResumedPassed, "test": stepmodel.HoldReleased, "lint": stepmodel.HoldExpired}}
	if counts == nil || !reflect.DeepEqual(*counts, want) {
		t.Fatalf("HoldCounts = %+v, want %+v", counts, want)
	}
}

func assertStatsNextCleanPass(t *testing.T, rows []model.RepairedRunStats, want string) {
	t.Helper()
	if len(rows) != 1 || rows[0].NextCleanRunID != want {
		t.Fatalf("repaired runs = %+v, want next clean run %q", rows, want)
	}
	passed := rows[0].NextCleanRunPassed
	if want == "" && passed != nil || want != "" && (passed == nil || !*passed) {
		t.Fatalf("repaired run = %+v, want passing verdict only for a known clean run", rows[0])
	}
}
