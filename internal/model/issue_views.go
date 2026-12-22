package model

import (
	"strings"
	"time"
)

const (
	IssueViewOpen       = "open"
	IssueViewInProgress = "in-progress"
	IssueViewIdle       = "idle"
	IssueViewTodo       = "todo"
	IssueViewBacklog    = "backlog"
	IssueViewClosed     = "closed"
)

func ValidIssueView(view string) bool {
	switch view {
	case "", IssueViewOpen, IssueViewInProgress, IssueViewIdle, IssueViewBacklog, IssueViewClosed:
		return true
	}
	return false
}

// WorkspaceView projects authored priority and observed work in precedence order.
func (v Issue) WorkspaceView(now time.Time) string {
	switch {
	case v.State == IssueClosed:
		return IssueViewClosed
	case v.RunLive || v.Lock != nil && v.Lock.Live(now):
		return IssueViewInProgress
	case v.Priority == IssueBacklog:
		return IssueViewBacklog
	case v.LastWorker != nil || v.Lock != nil:
		return IssueViewIdle
	default:
		return IssueViewTodo
	}
}

func (f IssueFilter) MatchesView(view string) bool {
	switch f.View {
	case "":
		return f.State == "all" || f.State == "closed" && view == IssueViewClosed || issueViewRank(view) < 3 ||
			view == IssueViewBacklog && f.Priority != "" && f.IncludesPriority(IssueBacklog)
	case IssueViewOpen:
		return issueViewRank(view) < 3
	default:
		return f.View == view
	}
}

func issueViewRank(view string) int {
	switch view {
	case IssueViewInProgress:
		return 0
	case IssueViewIdle:
		return 1
	case IssueViewTodo:
		return 2
	default:
		return 3
	}
}

// CountIssue counts the disjoint row view and its membership of the open view.
func (c *IssueCounts) CountIssue(view string, n int) {
	c.countView(view, n)
	if issueViewRank(view) < 3 {
		c.countOpen(n)
	}
}

func (c *IssueCounts) countOpen(n int) {
	c.countView(IssueViewOpen, n)
	c.Open += n
}

func (c *IssueCounts) countView(view string, n int) {
	if c.Views == nil {
		c.Views = map[string]int{IssueViewOpen: 0, IssueViewInProgress: 0, IssueViewIdle: 0, IssueViewTodo: 0, IssueViewBacklog: 0, IssueViewClosed: 0}
	}
	c.Views[view] += n
	switch view {
	case IssueViewIdle:
		c.Idle += n
	case IssueViewBacklog:
		c.Backlog += n
	case IssueViewClosed:
		c.Closed += n
	}
}

// IssueCodeRef preserves complete refs and qualifies bare branch names.
func IssueCodeRef(ref string) string {
	if ref != "" && !strings.HasPrefix(ref, "refs/") {
		return "refs/heads/" + ref
	}
	return ref
}
