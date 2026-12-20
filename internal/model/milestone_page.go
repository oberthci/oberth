package model

import (
	"cmp"
	"slices"
	"strings"
)

// PageMilestones uses independent panel cursors; IDs locate rows in due/open order.
// A selected milestone summary includes its parent independently of panel paging.
func (w *IssueWorkspace) PageMilestones(f IssueFilter) {
	if f.WorkspaceMilestone > 0 {
		slices.SortFunc(w.Milestones, func(a, b MilestoneProgress) int { return cmp.Compare(b.ID, a.ID) })
		return
	}
	view := f.View
	if f.MilestoneState == "closed" {
		view = "closed"
	}
	query := strings.ToLower(f.MilestoneQuery)
	rows := slices.DeleteFunc(w.Milestones, func(m MilestoneProgress) bool {
		if f.MilestoneState != "" && (string(m.State) != f.MilestoneState || f.MilestoneState != "closed" && milestoneViewCount(m.Counts, view) == 0) {
			return true
		}
		return !strings.Contains(strings.ToLower(m.Title), query) && !strings.Contains(strings.ToLower(m.ShortTitle), query)
	})
	slices.SortFunc(rows, compareMilestones)
	w.Total = len(rows)
	start, end := milestoneBounds(rows, f)
	w.Offset = start
	w.Milestones = rows[start:end]
	if len(w.Milestones) > 0 {
		if start > 0 {
			w.After = w.Milestones[0].ID
		}
		if end < w.Total {
			w.Before = w.Milestones[len(w.Milestones)-1].ID
		}
	}
}

func (f IssueFilter) ValidMilestonePaging() bool {
	return (f.MilestoneState == "" || f.MilestoneState == "open" || f.MilestoneState == "closed") && f.MilestoneLimit >= 0 && f.MilestoneLimit <= 50 && f.MilestoneBefore >= 0 && f.MilestoneAfter >= 0 && (f.MilestoneBefore == 0 || f.MilestoneAfter == 0)
}

func compareMilestones(a, b MilestoneProgress) int {
	if a.Due != b.Due {
		if a.Due == "" {
			return 1
		}
		if b.Due == "" {
			return -1
		}
		return cmp.Compare(a.Due, b.Due)
	}
	if n := cmp.Compare(b.Counts.Open, a.Counts.Open); n != 0 {
		return n
	}
	return cmp.Compare(b.ID, a.ID)
}

func milestoneBounds(rows []MilestoneProgress, f IssueFilter) (int, int) {
	start, end := 0, len(rows)
	cursor := f.MilestoneBefore
	if f.MilestoneAfter > 0 {
		cursor = f.MilestoneAfter
	}
	if cursor > 0 {
		// Missing/deleted/hidden cursors yield an empty page without revealing existence.
		start, end = 0, 0
		for i, m := range rows {
			if m.ID != cursor {
				continue
			}
			if f.MilestoneAfter > 0 {
				end = i
			} else {
				start, end = i+1, len(rows)
			}
			break
		}
	}
	limit := f.MilestoneLimit
	if limit == 0 {
		limit = 20
	}
	if f.MilestoneAfter > 0 {
		start = max(0, end-limit)
	} else {
		end = min(end, start+limit)
	}

	return start, end
}

func milestoneViewCount(c *IssueCounts, view string) int {
	if view == "closed" {
		return c.Closed
	}
	if view == IssueViewOpen || view == "" {
		return c.Open
	}
	return c.Views[view]
}
