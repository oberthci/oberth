package store

import (
	"reflect"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// A run-scoped read answers that run's hold record and nothing of another run
// started in the same window (#2581).
func TestAssistStatsOneRunEqualsItsHoldRecord(t *testing.T) {
	s, r := statsFixture(t)
	var other string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT id FROM runs WHERE id<>?`, r.ID).Scan(&other))
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET origin=json_set(origin,'$.assist_requested',json('true')) WHERE id=?`, other)
	requireOK(t, err)
	now := testOptions().Clock()
	window := stateport.AssistStatsFilter{Since: now.Add(-3 * time.Hour), Until: now.Add(time.Hour), Repositories: []string{r.Repo}}
	all, err := s.AssistStats(t.Context(), window)
	requireOK(t, err)
	window.RunID = r.ID
	one, err := s.AssistStats(t.Context(), window)
	requireOK(t, err)
	record, err := s.HoldCounts(t.Context(), r.ID)
	requireOK(t, err)
	c := one.Totals
	answer := model.HoldCounts{Offered: c.HoldsOffered, Opened: c.HoldsOpened, ExecPatchOrResume: c.HoldsWithExecPatchOrResume, PatchOrResume: c.HoldsWithPatchOrResume, Resumed: c.HoldsResumed, Failed: c.HoldsFailed, Passed: c.HoldsPassed}
	if record == nil {
		t.Fatal("missing hold counts for", r.ID)
	}
	counts := *record
	counts.StepEnds = nil
	if !reflect.DeepEqual(answer, counts) || answer.Offered != 5 || c.RunCount != 1 || one.Partial {
		t.Fatalf("run answer %+v over %d runs, hold record %+v", answer, c.RunCount, record)
	}
	if all.Totals.RunCount < 2 {
		t.Fatal("fixture window lacks a second run", all.Totals)
	}
	window.RunID = other
	none, err := s.AssistStats(t.Context(), window)
	requireOK(t, err)
	if none.Totals.HoldsOffered != 0 || none.Totals.RunCount != 1 || len(none.Totals.TopHoldRuns) != 0 {
		t.Fatal("another run's read counted this run's holds", none.Totals)
	}
}
