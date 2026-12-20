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

func TestIssueDetailAgentBookingClone(t *testing.T) {
	original := Issue{Agents: &AgentsOnline{
		ByVendor: map[string]int{"claude": 1},
		Rows:     []OnlineAgent{{Agent: "worker", Issues: []int64{7}, LastAction: &AgentAction{Operation: "ping"}}},
		Count:    1,
	}}
	clone := original.Clone()
	clone.Agents.ByVendor["claude"] = 2
	clone.Agents.Rows[0].Agent = "other"
	clone.Agents.Rows[0].Issues[0] = 8
	clone.Agents.Rows[0].LastAction.Operation = "tools/list"
	row := original.Agents.Rows[0]
	if original.Agents.ByVendor["claude"] != 1 || row.Agent != "worker" || row.Issues[0] != 7 || row.LastAction.Operation != "ping" {
		t.Fatal("clone changed original bookings", original.Agents)
	}
}

func TestMilestonePanelFiltersBeforeWindow(t *testing.T) {
	rows := []MilestoneProgress{}
	for i := int64(1); i <= 25; i++ {
		state := IssueClosed
		if i > 22 {
			state = IssueOpen
		}
		rows = append(rows, MilestoneProgress{Issue: Issue{ID: i, Title: "Example phase", State: state}, Counts: &IssueCounts{Open: 1, Views: map[string]int{"backlog": 1}}})
	}
	page := IssueWorkspace{Milestones: rows}
	page.PageMilestones(IssueFilter{MilestoneState: "open", MilestoneLimit: 2, View: "open"})
	if page.Total != 3 || len(page.Milestones) != 2 || page.Before == 0 {
		t.Fatal(page)
	}
	for _, m := range page.Milestones {
		if m.State != IssueOpen {
			t.Fatal(m)
		}
	}
	page = IssueWorkspace{Milestones: rows}
	page.PageMilestones(IssueFilter{MilestoneState: "open", View: "review"})
	if page.Total != 0 {
		t.Fatal("view must filter before paging", page)
	}
}

func TestArchivedMilestonePanelUsesClosedAcrossIssueViews(t *testing.T) {
	for _, view := range []string{"all", "working", "review", "blocked", "idle", "merged", "backlog", "closed"} {
		t.Run(view, func(t *testing.T) {
			page := IssueWorkspace{Milestones: []MilestoneProgress{
				{Issue: Issue{ID: 7, State: IssueClosed}, Counts: &IssueCounts{Closed: 3}},
				{Issue: Issue{ID: 8, State: IssueClosed}, Counts: &IssueCounts{Open: 1}},
			}}
			page.PageMilestones(IssueFilter{MilestoneState: "closed", View: view, MilestoneLimit: 2})
			if page.Total != 2 || len(page.Milestones) != 2 || page.Milestones[0].ID != 8 || page.Milestones[1].ID != 7 {
				t.Fatal("archived panel must retain zero Closed counts independently of issue view", page)
			}
		})
	}
}
