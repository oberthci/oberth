package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestRunCountsCreationWindowSurvivesClockReversal(t *testing.T) {
	s := testStore(t)
	r, _ := accepted(t, s, "early-today")
	day := r.CreatedAt.UTC().Truncate(24 * time.Hour)
	accepted(t, s, "later-today")
	accepted(t, s, "newest-old")
	for _, v := range []struct {
		id      string
		created time.Time
		started time.Time
	}{
		{"early-today", day, day.Add(-time.Hour)},
		{"later-today", day.Add(time.Hour), day.Add(time.Hour)},
		{"newest-old", day.Add(-time.Hour), day.Add(-time.Hour)},
	} {
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.created_at',?,'$.started_at',?) WHERE id=?`, v.created.Format(timestampFormat), v.started.Format(timestampFormat), v.id)
		requireOK(t, err)
	}
	groups, err := s.RunCountGroups(t.Context(), stateport.RunFilter{Since: day, Limit: 1, Repositories: []string{r.Repo}})
	requireOK(t, err)
	if len(groups) != 1 || groups[0].Count != 2 {
		t.Fatal("creation window must ignore start clocks, sequence and page limit", groups)
	}
}

func TestRunCreationBoundsAreExactAndIndependentOfStart(t *testing.T) {
	s := testStore(t)
	day := time.Date(2026, 11, 16, 0, 0, 0, 0, time.UTC)
	repo := seedCreationBoundaries(t, s, day)
	for _, v := range []struct {
		since time.Time
		until *time.Time
		want  int
	}{
		{day, new(day.Add(24 * time.Hour)), 3},
		{time.Time{}, new(day.Add(24 * time.Hour)), 5},
		{day, nil, 5},
		{day, new(day), 0},
		{time.Time{}, new(time.Time{}), 0},
	} {
		filter := stateport.RunFilter{Since: v.since, Until: v.until, Repositories: []string{repo}, Limit: 100}
		groups, err := s.RunCountGroups(t.Context(), filter)
		requireOK(t, err)
		total := 0
		for _, group := range groups {
			total += group.Count
		}
		rows, err := s.Runs(t.Context(), filter)
		requireOK(t, err)
		if total != v.want || len(rows) != v.want {
			t.Fatal(v, groups, len(rows))
		}
	}
}

func seedCreationBoundaries(t *testing.T, s *Store, day time.Time) string {
	t.Helper()
	end := day.Add(24 * time.Hour)
	repo := ""
	for _, v := range []struct {
		id               string
		created, started time.Time
	}{
		{"before", day.Add(-time.Nanosecond), day.Add(time.Hour)},
		{"begin", day, day.Add(-time.Hour)},
		{"middle", day.Add(time.Hour), day.Add(time.Hour)},
		{"end-inside", end.Add(-time.Nanosecond), end.Add(time.Hour)},
		{"end-boundary", end, end},
		{"future", end.Add(time.Nanosecond), end.Add(time.Hour)},
		{"newest-old", day.Add(-time.Nanosecond), day},
	} {
		r, _ := accepted(t, s, v.id)
		repo = r.Repo
		_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET summary=json_set(summary,'$.created_at',?,'$.started_at',?) WHERE id=?`, v.created.Format(timestampFormat), v.started.Format(timestampFormat), v.id)
		requireOK(t, err)
	}
	return repo
}
