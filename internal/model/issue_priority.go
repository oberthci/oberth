package model

import "strings"

// IssuePriority is the owner's urgency for an issue, independent of work state.
type IssuePriority string

const (
	IssueHigh   IssuePriority = "high"
	IssueMedium IssuePriority = "medium"
	IssueLow    IssuePriority = "low"
)

func (p IssuePriority) Default() IssuePriority {
	if p == "" {
		return IssueMedium
	}
	return p
}

func (p IssuePriority) Validate() error {
	if p != IssueHigh && p != IssueMedium && p != IssueLow {
		return workspaceInvalid("invalid issue priority", "Use high, medium or low.")
	}
	return nil
}

func (f IssueFilter) ValidatePriority() error {
	if f.Priority == "" {
		return nil
	}
	for p := range strings.SplitSeq(f.Priority, ",") {
		if err := IssuePriority(p).Validate(); err != nil {
			return err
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

// CountPriority splits open issues by priority; closed issues stay separate.
func (c *IssueCounts) CountPriority(view string, p IssuePriority, n int) {
	if view == "closed" {
		return
	}
	switch p {
	case IssueHigh:
		c.High += n
	case IssueMedium:
		c.Medium += n
	case IssueLow:
		c.Low += n
	}
}
