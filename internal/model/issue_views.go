package model

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// IssueView assigns one workspace view without changing authored work status.
// A live claim wins; deliberate handoffs and delivery win over idle history.
func IssueView(state IssueState, status string, lock *IssueLock, now time.Time) string {
	switch {
	case state == IssueClosed:
		return "closed"
	case lock != nil && lock.Live(now):
		return "working"
	case status == "review":
		return "review"
	case status == "waiting":
		return "blocked"
	case status == "landed" || status == "released":
		return "merged"
	case lock != nil && !lock.Migrated && lock.Stale(now):
		return "idle"
	default:
		return "backlog"
	}
}

func ValidIssueView(view string) bool {
	switch view {
	case "", "all", "working", "review", "blocked", "idle", "merged", "closed", "backlog":
		return true
	}
	return false
}

func (p IssuePatch) validateWaiting() error {
	if p.WaitingReason == nil {
		if p.WorkStatus != nil && *p.WorkStatus == IssueWaiting {
			return workspaceInvalid("blocked reason required", "Supply waiting_reason with at most 40 characters.")
		}
		return nil
	}
	reason := *p.WaitingReason
	if strings.TrimSpace(reason) == "" || utf8.RuneCountInString(reason) > 40 || strings.ContainsFunc(reason, unicode.IsControl) || strings.ContainsAny(reason, "\u2028\u2029") {
		return workspaceInvalid("invalid blocked reason", "Use one line of 1 to 40 characters in waiting_reason.")
	}
	return nil
}

// WorkspaceView uses the same claim and delivery precedence for list and detail reads.
func (v Issue) WorkspaceView(now time.Time) string {
	lock := v.Lock
	if lock == nil {
		lock = v.LastWorker
	}
	status := string(v.WorkStatus)
	if v.Delivery == "landed" || v.Delivery == "released" {
		status = v.Delivery
	}
	return IssueView(v.State, status, lock, now)
}

func (f IssueFilter) MatchesView(view string) bool {
	return f.View == "" || f.View == "all" || f.View == view
}

func (f IssueFilter) ViewFor(v Issue, now time.Time) string {
	if f.View == "" {
		return ""
	}
	return v.WorkspaceView(now)
}

func (c *IssueCounts) CountView(view string, n int) {
	if view == "" || n == 0 {
		return
	}
	if c.Views == nil {
		c.Views = map[string]int{}
	}
	c.Views[view] += n
}
