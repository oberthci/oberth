package fake_test

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/fake"
)

func TestRunFilterQueryMatchesIndividualFields(t *testing.T) {
	f := fake.NewRuns(func() time.Time { return time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC) })
	f.SeedRepository(stateport.Repository{ID: 1, Upstream: "origin", Name: "team/widget", Canonical: "origin/team/widget"})
	r := stateport.Run{}
	r.ID, r.Repo, r.Ref = "abcdef12", "origin/team/widget", "refs/heads/topic"
	r.CommitSHA = new("feedface")
	f.SeedRun(r)
	for _, query := range []string{"ABCDEF", "FEEDFACE", "TEAM/WIDGET", "TOPIC", "abcdef12 feedface", "feedface origin/team/widget"} {
		rows, err := f.Runs(t.Context(), stateport.RunFilter{Query: query, Limit: 50})
		want := 1
		if query == "abcdef12 feedface" || query == "feedface origin/team/widget" {
			want = 0
		}
		if err != nil || len(rows) != want {
			t.Fatalf("query %q: rows=%d want=%d err=%v", query, len(rows), want, err)
		}
	}
}
