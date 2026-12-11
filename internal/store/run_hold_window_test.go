package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHoldWindowSQLMatchesLiveInspection(t *testing.T) {
	cutoff := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, status := range []stepmodel.RunStatus{stepmodel.RunQueued, stepmodel.RunRunning, stepmodel.RunPassed, stepmodel.RunFailed, stepmodel.RunCancelled} {
		for _, end := range []*time.Time{nil, new(cutoff.Add(-time.Nanosecond)), new(cutoff), new(cutoff.Add(time.Nanosecond))} {
			t.Run(string(status)+"/"+timeLabel(end), func(t *testing.T) {
				checkHoldWindowQuery(t, status, end, cutoff)
			})
		}
	}
}

func checkHoldWindowQuery(t *testing.T, status stepmodel.RunStatus, end *time.Time, cutoff time.Time) {
	t.Helper()
	s := testStore(t)
	r, _ := accepted(t, s, "window")
	r.Status, r.FinishedAt = status, end
	var finished any
	if end != nil {
		finished = end.Format(time.RFC3339Nano)
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET status=?,summary=json_set(summary,'$.status',?,'$.finished_at',?) WHERE id=?`, status, status, finished, r.ID)
	requireOK(t, err)
	want := 1
	if !r.WithinHoldWindow(cutoff) {
		want = 0
	}
	for name, f := range map[string]stateport.RunFilter{
		"history":            {},
		"latest":             {Latest: true},
		"latest_repository":  {LatestRepository: true},
		"current_refs":       {CurrentRefs: true, Latest: true},
		"current_repository": {CurrentRefs: true, LatestRepository: true},
	} {
		t.Run(name, func(t *testing.T) {
			f.HoldFinishedSince, f.Limit = &cutoff, 10
			rows, err := s.Runs(t.Context(), f)
			requireOK(t, err)
			if len(rows) != want {
				t.Fatal("SQL/live window mismatch", rows, want)
			}
			groups, err := s.RunCountGroups(t.Context(), f)
			requireOK(t, err)
			if len(groups) != want || want == 1 && groups[0].Count != 1 {
				t.Fatal(groups, want)
			}
		})
	}
	rows, err := s.Runs(t.Context(), stateport.RunFilter{Limit: 10})
	requireOK(t, err)
	if len(rows) != 1 {
		t.Fatal("window contaminated unfiltered page cache", rows)
	}
}

func timeLabel(at *time.Time) string {
	if at == nil {
		return "unfinished"
	}
	return at.Format(time.RFC3339Nano)
}
