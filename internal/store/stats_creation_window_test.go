package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestAssistStatsUsesRunCreationWindow(t *testing.T) {
	s, r := statsFixture(t)
	started := *r.StartedAt
	for _, test := range []struct {
		name                  string
		created, since, until time.Time
		runs, holds           int
	}{
		{"created at since, started after until", started.Add(-time.Hour), started.Add(-time.Hour), started.Add(-time.Minute), 1, 5},
		{"created before since, started inside", started.Add(-time.Hour), started.Add(-time.Minute), started.Add(time.Minute), 0, 0},
		{"created at until", started, started.Add(-time.Hour), started, 0, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.created_at',?) WHERE id=?`, test.created.Format(timestampFormat), r.ID)
			requireOK(t, err)
			got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{RunID: r.ID, Since: test.since, Until: test.until})
			requireOK(t, err)
			if got.Partial || got.Totals.WindowRunCount != test.runs || got.Totals.HoldsOffered != test.holds {
				t.Fatal("wrong creation cohort", got.Totals)
			}
		})
	}
}
