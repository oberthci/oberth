package fake

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistStatsFakeStartOrder(t *testing.T) {
	now := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	older := now.Add(-time.Hour)
	for _, r := range []stateport.Run{
		{RunSummary: stepmodel.RunSummary{ID: "newest", CreatedAt: now.Add(-3 * time.Hour), StartedAt: new(now.Add(-time.Minute))}, Sequence: 1},
		{RunSummary: stepmodel.RunSummary{ID: "same-ms", CreatedAt: older, StartedAt: new(older.Add(100 * time.Microsecond))}, Sequence: 2},
		{RunSummary: stepmodel.RunSummary{ID: "queued", CreatedAt: older}, Sequence: 3},
	} {
		r.Repo = "origin/team/example"
		r.Origin = model.RunOrigin{RunCause: model.RunCause{AssistRequested: true}}
		f.SeedRun(r)
	}
	facts := f.statsFacts(stateport.AssistStatsFilter{Since: now.Add(-2 * time.Hour), Until: now})
	if len(facts) != 3 || facts[0].Run.ID != "newest" || facts[1].Run.ID != "queued" || facts[2].Run.ID != "same-ms" {
		t.Fatal("fake start/sequence order differs from SQLite", facts)
	}
}
