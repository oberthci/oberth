package contracttest

import (
	"cmp"
	"fmt"
	"slices"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// MilestonePanel exercises name search and bidirectional pages over hundreds of groups.
func MilestonePanel(t *testing.T, p MilestonePort) {
	t.Helper()
	expected := seedMilestonePanel(t, p)
	checkMilestonePanelPages(t, p, expected)
	checkMilestonePanelSearch(t, p)
	checkMilestonePanelBounds(t, p)
}

func seedMilestonePanel(t *testing.T, p MilestonePort) []model.Issue {
	t.Helper()
	a := stateport.Action{Actor: "operator", Caller: actor.Actor{Identity: "operator", Admin: true}}
	expected := []model.Issue{}
	for i := range 235 {
		due := ""
		if i%10 != 0 {
			due = fmt.Sprintf("2027-01-%02d", 1+i%9)
		}
		v, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: fmt.Sprintf("Phase %03d", i), Body: "Body-only needle", Upstream: "origin", Due: due})
		if err != nil {
			t.Fatal(err)
		}
		expected = append(expected, v)
	}
	// This one wins the open-count tie on its due date even though its ID is older.
	_, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "Shared panel work", Upstream: "origin", Milestones: []int64{expected[1].ID, expected[2].ID}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueMilestone, Title: "Phase hidden", Upstream: "other"})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[int64]int{expected[1].ID: 1, expected[2].ID: 1}
	slices.SortFunc(expected, func(a, b model.Issue) int {
		da, db := a.Due, b.Due
		if da == "" {
			da = "9999"
		}
		if db == "" {
			db = "9999"
		}
		if n := cmp.Compare(da, db); n != 0 {
			return n
		}
		if n := cmp.Compare(counts[b.ID], counts[a.ID]); n != 0 {
			return n
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return expected
}

func readPanel(t *testing.T, p MilestonePort, f model.IssueFilter) *model.IssueWorkspace {
	t.Helper()
	f.Workspace = true
	f.Limit = 1
	page, err := p.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, f)
	if err != nil {
		t.Fatal(err)
	}
	return page.Workspace
}

func panelIDs(w *model.IssueWorkspace) []int64 {
	out := []int64{}
	for _, v := range w.Milestones {
		out = append(out, v.ID)
	}
	return out
}

func checkMilestonePanelPages(t *testing.T, p MilestonePort, expected []model.Issue) {
	t.Helper()
	f := model.IssueFilter{MilestoneLimit: 17}
	all := []int64{}
	pages := []*model.IssueWorkspace{}
	for {
		w := readPanel(t, p, f)
		if w.Total != 235 || len(w.Milestones) > 17 || w.Offset != len(all) {
			t.Fatal("panel bounds/scope", w)
		}
		all = append(all, panelIDs(w)...)
		pages = append(pages, w)
		if w.Before == 0 {
			break
		}
		f.MilestoneBefore = w.Before
		if len(pages) > 20 {
			t.Fatal("panel cursor did not advance")
		}
	}
	want := []int64{}
	for _, v := range expected {
		want = append(want, v.ID)
	}
	if !slices.Equal(all, want) {
		t.Fatal("due/open/ID order or page membership", all, want)
	}
	for i := len(pages) - 1; i > 0; i-- {
		w := readPanel(t, p, model.IssueFilter{MilestoneLimit: 17, MilestoneAfter: pages[i].After})
		if !slices.Equal(panelIDs(w), panelIDs(pages[i-1])) {
			t.Fatal("newer page skipped/repeated a row", i, panelIDs(w), panelIDs(pages[i-1]))
		}
	}
}

func checkMilestonePanelSearch(t *testing.T, p MilestonePort) {
	t.Helper()
	for _, test := range []struct {
		query string
		total int
	}{{"pHaSe 1", 100}, {"Body-only needle", 0}, {"Phase hidden", 0}, {"%", 0}} {
		w := readPanel(t, p, model.IssueFilter{MilestoneQuery: test.query, MilestoneLimit: 50})
		if w.Total != test.total || len(w.Milestones) != min(50, test.total) {
			t.Fatal("name search", test, w)
		}
	}
	w := readPanel(t, p, model.IssueFilter{})
	if len(w.Milestones) != 20 || w.Before == 0 {
		t.Fatal("default panel bound", w)
	}
	for _, f := range []model.IssueFilter{{MilestoneBefore: 999999}, {MilestoneAfter: 999999}} {
		if w := readPanel(t, p, f); len(w.Milestones) != 0 {
			t.Fatal("missing cursor disclosed rows", w)
		}
	}
}

func checkMilestonePanelBounds(t *testing.T, p MilestonePort) {
	t.Helper()
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	for _, f := range []model.IssueFilter{{MilestoneLimit: 51}, {MilestoneBefore: 1, MilestoneAfter: 2}, {MilestoneLimit: -1}} {
		f.Limit = 1
		f.Workspace = true
		if _, err := p.ScopedIssues(t.Context(), scope, f); err == nil {
			t.Fatal("invalid panel paging accepted", f)
		}
	}
}
