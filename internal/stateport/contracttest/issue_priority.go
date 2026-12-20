package contracttest

import (
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// IssuePriorities pins the same priority lifecycle, filters and counts in both stores.
func IssuePriorities(t *testing.T, p MilestonePort) {
	t.Helper()
	a := stateport.Action{Actor: "operator", Caller: actor.Actor{Identity: "operator", Admin: true}}
	rows := priorityRows(t, p, a)
	checkPriorityPages(t, p, rows)
	checkPriorityEdits(t, p, a, rows)
	checkPriorityScope(t, p, a)
	checkPriorityFilterRefusals(t, p)
}

func priorityRows(t *testing.T, p MilestonePort, a stateport.Action) []model.Issue {
	t.Helper()
	rows := []model.Issue{}
	for _, priority := range []model.IssuePriority{"", model.IssueHigh, model.IssueLow} {
		row, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Priority example", Upstream: "origin", Priority: priority})
		mustRun(t, err)
		if row.Priority != priority.Default() {
			t.Fatal("create lost priority", row)
		}
		got := readLifecycleIssue(t, p, row.ID)
		if got.Priority != row.Priority {
			t.Fatal("read lost priority", got)
		}
		rows = append(rows, row)
	}
	return rows
}

func checkPriorityPages(t *testing.T, p MilestonePort, rows []model.Issue) {
	t.Helper()
	for _, value := range []string{"", "high,medium", "low", "none"} {
		q := model.IssueFilter{Priority: value, State: "open", Limit: 10}
		page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, q)
		mustRun(t, err)
		want := 0
		for _, row := range rows {
			if q.IncludesPriority(row.Priority) {
				want++
			}
		}
		if page.Total != want || len(page.Issues) != want || page.Counts.Open != want || page.Counts.High+page.Counts.Medium+page.Counts.Low != len(rows) {
			t.Fatal("priority page/count mismatch", value, page)
		}
		for _, row := range page.Issues {
			if !q.IncludesPriority(row.Priority) {
				t.Fatal("wrong priority", row)
			}
		}
	}
}

func checkPriorityEdits(t *testing.T, p MilestonePort, a stateport.Action, rows []model.Issue) {
	t.Helper()
	changed, err := p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: rows[2].ID, Priority: new(model.IssueHigh)})
	mustRun(t, err)
	if changed.Priority != model.IssueHigh || changed.Revision != rows[2].Revision+1 {
		t.Fatal("edit lost priority or revision", changed)
	}
	changed, err = p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: changed.ID, Body: new("Edited body")})
	mustRun(t, err)
	if changed.Priority != model.IssueHigh {
		t.Fatal("body edit reset priority")
	}
	mustRun(t, p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: changed.ID, Revision: changed.Revision}))
	page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: model.IssueViewOpen, Limit: 10})
	mustRun(t, err)
	if page.Counts.Open != 2 || page.Counts.Closed != 1 || page.Counts.High != 1 || page.Counts.Medium != 1 || page.Counts.Low != 0 {
		t.Fatal("closed priority counted as open", page.Counts)
	}
	for _, priority := range []model.IssuePriority{"urgent", ""} {
		if _, err := p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: rows[0].ID, Priority: &priority}); err == nil {
			t.Fatal("invalid priority accepted", priority)
		}
	}
}

func checkPriorityScope(t *testing.T, p MilestonePort, a stateport.Action) {
	t.Helper()
	hidden, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Other scope", Upstream: "other", Priority: model.IssueHigh})
	mustRun(t, err)
	page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Priority: "high", Limit: 10})
	mustRun(t, err)
	if page.Total != 1 || page.Counts.High != 1 {
		t.Fatal("priority escaped authorized scope", hidden.ID, page)
	}
}

func checkPriorityFilterRefusals(t *testing.T, p MilestonePort) {
	t.Helper()
	for _, priority := range []string{"urgent", "HIGH", "high,urgent", "high,"} {
		_, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Priority: priority, Limit: 10})
		if err == nil {
			t.Fatal("invalid priority filter accepted", priority)
		}
	}
}
