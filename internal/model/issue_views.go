package model

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// view assigns one workspace view without changing authored work status.
// Delivery and handoffs win over live work; ended claims are immediately idle.
func (v Issue) view(status string, lock *IssueLock, now time.Time) string {
	switch {
	case v.State == IssueClosed:
		return "closed"
	case status == "review":
		return "review"
	case status == "waiting":
		return "blocked"
	case status == "merged" || status == "released":
		return "merged"
	case v.RunLive || lock != nil && lock.Live(now):
		return "working"
	case lock != nil && !lock.Live(now):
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

// ValidateWaiting checks the same authored reason for native writes and imports.
func (p IssuePatch) ValidateWaiting() error {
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
	if v.Delivery == "merged" || v.Delivery == "released" {
		status = v.Delivery
	}
	return v.view(status, lock, now)
}

func (f IssueFilter) MatchesView(view string) bool {
	return f.View == "" || f.View == "all" || f.View == view
}

// CountIssue counts the same disjoint view printed by every issue surface.
func (c *IssueCounts) CountIssue(view, delivery string, n int) {
	if n == 0 {
		return
	}
	if c.Views == nil {
		c.Views = map[string]int{}
	}
	c.Views[view] += n
	if view == "closed" {
		c.Closed += n
		return
	}
	c.Open += n
	switch view {
	case "working":
		c.Working += n
	case "review":
		c.Review += n
	case "blocked":
		c.Blocked += n
	case "idle":
		c.Idle += n
	case "backlog":
		c.Backlog += n
	case "merged":
		c.Merged += n
		if delivery == "released" {
			c.Released += n
		}
	}
}

// IssueCodeRef preserves complete refs and qualifies bare branch names.
func IssueCodeRef(ref string) string {
	if ref != "" && !strings.HasPrefix(ref, "refs/") {
		return "refs/heads/" + ref
	}
	return ref
}
