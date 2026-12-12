package model

import "testing"

func TestIssueDetailMilestoneSummaryClone(t *testing.T) {
	original := Issue{MilestoneSummary: &IssueMilestoneSummary{ID: 7, Title: "Plan", Counts: &IssueCounts{Open: 1, Views: map[string]int{"backlog": 1}, LeaseAgents: []string{"agent"}}}}
	clone := original.Clone()
	clone.MilestoneSummary.Title = "Changed"
	clone.MilestoneSummary.Counts.Open = 2
	clone.MilestoneSummary.Counts.Views["backlog"] = 2
	clone.MilestoneSummary.Counts.LeaseAgents[0] = "changed"
	want := original.MilestoneSummary
	if want.Title != "Plan" || want.Counts.Open != 1 || want.Counts.Views["backlog"] != 1 || want.Counts.LeaseAgents[0] != "agent" {
		t.Fatal("clone changed read observations", want)
	}
}
