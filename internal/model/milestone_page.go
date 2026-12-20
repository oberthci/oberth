package model

import (
	"cmp"
	"slices"
	"strings"
)

// PageMilestones orders visible families before applying the panel cursor.
// A selected milestone summary includes its parent independently of panel paging.
func (w *IssueWorkspace) PageMilestones(f IssueFilter) {
	if f.WorkspaceMilestone > 0 {
		slices.SortFunc(w.Milestones, func(a, b MilestoneProgress) int { return cmp.Compare(b.ID, a.ID) })
		return
	}
	rows := slices.DeleteFunc(w.Milestones, func(m MilestoneProgress) bool { return !f.MatchesMilestone(m) })
	rows = orderMilestones(rows)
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

// MatchesMilestone applies the panel's own state and text selectors.
func (f IssueFilter) MatchesMilestone(m MilestoneProgress) bool {
	if f.MilestoneState != "" && string(m.State) != f.MilestoneState {
		return false
	}
	query := strings.ToLower(f.MilestoneQuery)
	return strings.Contains(strings.ToLower(m.Title), query) || strings.Contains(strings.ToLower(m.ShortTitle), query)
}

func orderMilestones(rows []MilestoneProgress) []MilestoneProgress {
	slices.SortFunc(rows, compareMilestones)
	visible := make(map[int64]bool, len(rows))
	for _, row := range rows {
		visible[row.ID] = true
	}
	children := map[int64][]MilestoneProgress{}
	for _, row := range rows {
		if len(row.Milestones) > 0 && visible[row.Milestones[0]] {
			parent := row.Milestones[0]
			children[parent] = append(children[parent], row)
		}
	}
	if len(children) == 0 {
		return rows
	}
	ordered := make([]MilestoneProgress, 0, len(rows))
	for _, root := range rows {
		if len(root.Milestones) > 0 && visible[root.Milestones[0]] {
			continue
		}
		ordered = append(ordered, root)
		siblings := children[root.ID]
		slices.SortFunc(siblings, compareMilestoneOpen)
		ordered = append(ordered, siblings...)
	}
	return ordered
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
	return compareMilestoneOpen(a, b)
}

func compareMilestoneOpen(a, b MilestoneProgress) int {
	if n := cmp.Compare(b.Counts.Open, a.Counts.Open); n != 0 {
		return n
	}
	return cmp.Compare(b.ID, a.ID)
}

func milestoneBounds(rows []MilestoneProgress, f IssueFilter) (int, int) {
	limit := f.MilestoneLimit
	if limit == 0 {
		limit = 20
	}
	cursor := f.MilestoneBefore
	if f.MilestoneAfter > 0 {
		cursor = f.MilestoneAfter
	}
	anchor := slices.IndexFunc(rows, func(m MilestoneProgress) bool { return cursor > 0 && m.ID == cursor })
	return issueCursorWindow(len(rows), limit, anchor, f.MilestoneAfter > 0)
}
