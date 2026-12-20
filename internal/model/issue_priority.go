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

// IncludesViewPriority keeps backlog selectable independently of the priority toggles.
func (f IssueFilter) IncludesViewPriority(view string, p IssuePriority) bool {
	return view == IssueViewBacklog || f.IncludesPriority(p)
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
