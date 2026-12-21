package model

import "strings"

// IssuePriority is the owner's urgency for an issue, independent of work state.
type IssuePriority string

const (
	IssueHigh    IssuePriority = "high"
	IssueMedium  IssuePriority = "medium"
	IssueLow     IssuePriority = "low"
	IssueBacklog IssuePriority = "backlog"
)

func (p IssuePriority) Default() IssuePriority {
	if p == "" {
		return IssueMedium
	}
	return p
}

func (p IssuePriority) Validate() error {
	if p != IssueHigh && p != IssueMedium && p != IssueLow && p != IssueBacklog {
		return workspaceInvalid("invalid issue priority", "Use high, medium, low or backlog.")
	}
	return nil
}

func (f IssueFilter) ValidatePriority() error {
	if f.Priority == "" || f.Priority == "none" {
		return nil
	}
	for p := range strings.SplitSeq(f.Priority, ",") {
		if p == string(IssueBacklog) || IssuePriority(p).Validate() != nil {
			return workspaceInvalid("invalid issue priority filter", "Use high, medium, low or none.")
		}
	}
	return nil
}

func (f IssueFilter) IncludesPriority(p IssuePriority) bool {
	if f.Priority == "" {
		return true
	}
	for value := range strings.SplitSeq(f.Priority, ",") {
		if value == string(p) {
			return true
		}
	}
	return false
}

// SelectedPriority resolves the dashboard default for the tab being read.
func (f IssueFilter) SelectedPriority() string {
	if f.WebPriorityDefaults && f.Priority == "" {
		switch f.View {
		case "", IssueViewOpen, IssueViewIdle, IssueViewClosed:
			return "high,medium"
		}
	}
	return f.Priority
}

// IncludesViewPriority keeps backlog selectable independently of the priority toggles.
func (f IssueFilter) IncludesViewPriority(view string, p IssuePriority) bool {
	f.Priority = f.SelectedPriority()
	return view == IssueViewBacklog || f.IncludesPriority(p)
}

// IssuePrioritySelection describes the dashboard's active toggles and hidden low rows.
type IssuePrioritySelection struct {
	Selected  string `json:"selected"`
	LowHidden int    `json:"low_hidden"`
}

func (f IssueFilter) PrioritySelection(c IssueCounts) *IssuePrioritySelection {
	if !f.WebPriorityDefaults {
		return nil
	}
	out := &IssuePrioritySelection{Selected: f.SelectedPriority()}
	if !f.IncludesViewPriority(f.View, IssueLow) {
		out.LowHidden = c.Low
	}
	return out
}

// CountListIssue applies each destination tab's priority selection to its count.
func (f IssueFilter) CountListIssue(c *IssueCounts, view string, p IssuePriority) {
	if !f.WebPriorityDefaults || f.Priority != "" {
		if f.IncludesViewPriority(view, p) {
			c.CountIssue(view, 1)
		}
		return
	}
	f.View = view
	if view == IssueViewTodo {
		f.View = IssueViewOpen
	}
	if f.IncludesViewPriority(view, p) {
		c.countView(view, 1)
	}
	f.View = IssueViewOpen
	if issueViewRank(view) < 3 && f.IncludesViewPriority(view, p) {
		c.countOpen(1)
	}
}

// ForPriorityCounts keeps the row filters other than priority. Backlog shows open counts.
func (f IssueFilter) ForPriorityCounts() IssueFilter {
	f.Priority = ""
	if f.View == IssueViewBacklog {
		f.View = IssueViewOpen
	}
	return f
}

// CountSelectedPriority tracks all three choices in the selected set.
func (c *IssueCounts) CountSelectedPriority(p IssuePriority, n int) {
	if c.Priorities == nil {
		c.Priorities = map[string]int{"high": 0, "medium": 0, "low": 0}
	}
	switch p {
	case IssueHigh:
		c.High += n
	case IssueMedium:
		c.Medium += n
	case IssueLow:
		c.Low += n
	default:
		return
	}
	c.Priorities[string(p)] += n
}

// CountPriority retains the open-issue counts on workspace progress summaries.
func (c *IssueCounts) CountPriority(view string, p IssuePriority, n int) {
	if view == IssueViewClosed {
		p = ""
	}
	c.CountSelectedPriority(p, n)
}
