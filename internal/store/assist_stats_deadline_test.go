package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsDeadlineFailureNotOffered(t *testing.T) {
	for _, terminal := range []bool{false, true} {
		t.Run(map[bool]string{false: "running", true: "failed"}[terminal], func(t *testing.T) {
			s, r := assistFixture(t)
			plan := admissioncontract.Plan{Entries: []admissioncontract.PlanEntry{{Path: "build", HoldArmed: true}}}
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET admission=json_set(admission,'$.plan',json(?)) WHERE id=?`, encode(plan), r.ID)
			requireOK(t, err)
			// The live case retained no command timing. A native deadline verdict
			// alone explains why the killed helper cannot offer a hold.
			step := stepmodel.RunStep{Path: "build", Status: stepmodel.StepFailed, DisplayReason: "step timed out", FailureClass: stepmodel.FailureDeadline}
			requireOK(t, s.SaveProgress(t.Context(), r.ID, stateport.Progress{Steps: []stepmodel.RunStep{step}}))
			r, err = s.Run(t.Context(), r.ID)
			requireOK(t, err)
			if terminal {
				requireOK(t, s.Finish(t.Context(), stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunFailed}))
			}
			requireOK(t, s.Close())
			reopened, err := Open(t.Context(), s.path, testOptions())
			requireOK(t, err)
			defer reopened.Close()
			got, err := reopened.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(time.Hour), Repositories: []string{r.Repo}})
			requireOK(t, err)
			assertDeadlineStats(t, got)
		})
	}
}

func assertDeadlineStats(t *testing.T, got model.AssistStats) {
	t.Helper()
	c := got.Totals
	want := []model.AssistReasonCount{{Reason: "step timed out", Count: 1}}
	if c.HoldsNotOffered != 1 || c.FailedStepsWithoutRecordedHold != 0 || c.HoldsOffered != 0 || c.AssistedFailedRuns != 1 || !reflect.DeepEqual(c.NotOfferedReasons, want) || len(c.UnrecordedHoldReasons) != 0 {
		t.Fatal("deadline kill has no not-offered reason", got)
	}
	if got.Partial || len(got.Repositories) != 1 || !reflect.DeepEqual(got.Repositories[0].AssistStatsCounts, c) {
		t.Fatal("deadline reason lost from repository stats", got)
	}
}

func TestAssistStatsDeadlineDoesNotEraseRecordedHold(t *testing.T) {
	s, r := statsFixture(t)
	_, err := s.writer.ExecContext(t.Context(), `UPDATE native_steps SET value=? WHERE run_id=?`, encode([]stepmodel.RunStep{{Path: "build", Status: stepmodel.StepFailed, FailureClass: stepmodel.FailureDeadline}}), r.ID)
	requireOK(t, err)
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: r.CreatedAt.Add(-time.Hour), Until: r.CreatedAt.Add(3 * time.Hour)})
	requireOK(t, err)
	if got.Totals.HoldsOffered != 5 || got.Totals.HoldsNotOffered != 0 || len(got.Totals.NotOfferedReasons) != 0 || got.Totals.FailedStepsWithoutRecordedHold != 0 {
		t.Fatal("deadline claimed no hold despite a recorded cycle", got)
	}
}
