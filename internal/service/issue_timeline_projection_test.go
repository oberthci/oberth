package service

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestTimelineHandoff(t *testing.T) {
	now := time.Date(2027, 1, 11, 0, 30, 0, 0, time.FixedZone("east", 3600))
	parent := model.Issue{ID: 1, Kind: model.IssueMilestone, Due: "2027-01-31"}
	live := &model.IssueLock{Agent: "worker", ExpiresAt: now.Add(15 * time.Minute)}
	ready := "A note.\nREADY: " + strings.Repeat("a", 40) + " " + strings.Repeat("b", 32)
	rows := []model.Issue{
		{ID: 3, Kind: model.IssueMilestone, Due: "2027-01-10", Milestones: []int64{1}},
		{ID: 2, Kind: model.IssueMilestone, Due: "2027-01-10", Milestones: []int64{1}},
		{ID: 4, Kind: model.IssueMilestone, Due: "2027-01-03", Milestones: []int64{1}},
		{ID: 5, State: model.IssueOpen, Owner: "author", Labels: []string{"own:former"}, Lock: live, Milestones: []int64{2, 4}},
		{ID: 6, State: model.IssueOpen, Body: ready, Lock: live, Milestones: []int64{3}},
		{ID: 7, State: model.IssueOpen, Delivery: "released", Body: ready, Milestones: []int64{1}},
		{ID: 8, State: model.IssueClosed, Delivery: "released", Milestones: []int64{4}},
		{ID: 9, State: model.IssueOpen, Lock: &model.IssueLock{ExpiresAt: now}, Body: ready + "\nRework", Milestones: []int64{2}},
		{ID: 10, State: model.IssueOpen, Milestones: []int64{99}},
	}
	got := projectTimeline(parent, rows, now)
	if got.RefreshSeconds != 900 || got.Today != "2027-01-10" || got.Bands[1].ID != 2 || got.Bands[1].Start != got.Bands[2].Start || len(got.Lanes) != 2 {
		t.Fatal(got)
	}
	checkTimelineOwners(t, got.Lanes)
}

func checkTimelineOwners(t *testing.T, lanes []apicontract.TimelineLane) {
	t.Helper()
	first := lanes[0]
	if first.Owner != "author" || len(first.Issues) != 1 || first.Issues[0].State != "claimed" || first.Issues[0].Milestone != 4 || !first.Issues[0].Overdue {
		t.Fatal(first)
	}
	rest := lanes[1]
	if rest.Owner != "" || len(rest.Issues) != 4 {
		t.Fatal(rest)
	}
	for i, want := range []string{"ready", "released", "closed", "open"} {
		if bar := rest.Issues[i]; bar.State != want || bar.Overdue {
			t.Fatal(i, bar)
		}
	}
}
