package model

import (
	"cmp"
	"iter"
	"slices"
	"strings"
	"time"
)

// IssueListOrder is the complete sort key for a visible issue.
type IssueListOrder struct {
	ID                         int64
	View                       string
	Priority                   IssuePriority
	Changed, Closed, IdleSince time.Time
}

func (v Issue) ListOrder() IssueListOrder {
	key := IssueListOrder{ID: v.ID, View: v.View, Priority: v.Priority, Changed: v.UpdatedAt}
	if v.ClosedAt != nil {
		key.Closed = *v.ClosedAt
	}
	if v.IdleSince != nil {
		key.IdleSince = *v.IdleSince
	}
	return key
}

func priorityRank(priority IssuePriority) int {
	switch priority.Default() {
	case IssueHigh:
		return 0
	case IssueMedium:
		return 1
	case IssueLow:
		return 2
	default:
		return 3
	}
}

func (a IssueListOrder) Compare(b IssueListOrder) int {
	if v := cmp.Compare(issueViewRank(a.View), issueViewRank(b.View)); v != 0 {
		return v
	}
	if a.View == IssueViewClosed && b.View == IssueViewClosed {
		if v := b.Closed.Compare(a.Closed); v != 0 {
			return v
		}
	} else {
		if v := cmp.Compare(priorityRank(a.Priority), priorityRank(b.Priority)); v != 0 {
			return v
		}
		if v := b.Changed.Compare(a.Changed); v != 0 {
			return v
		}
	}
	return cmp.Compare(b.ID, a.ID)
}

// CompareListOrder preserves the all-state catalogue's ID order. The
// named views order rows by their workspace facts.
func (f IssueFilter) CompareListOrder(a, b IssueListOrder) int {
	if f.View == "" && f.State == "all" {
		return cmp.Compare(b.ID, a.ID)
	}
	if f.View == IssueViewIdle {
		a.Changed, b.Changed = a.IdleSince, b.IdleSince
	}
	return a.Compare(b)
}

// IssueListWindow returns the bounds around an anchor in the selected order.
func IssueListWindow(ids []int64, f IssueFilter) (int, int) {
	if f.After > 0 {
		return issueCursorWindow(len(ids), f.Limit, slices.Index(ids, f.After), true)
	}
	if f.Before > 0 {
		return issueCursorWindow(len(ids), f.Limit, slices.Index(ids, f.Before), false)
	}
	return issueCursorWindow(len(ids), f.Limit, -1, false)
}

// An anchor outside the selected order restarts at the first page.
func issueCursorWindow(total, limit, anchor int, newer bool) (int, int) {
	if anchor < 0 {
		return 0, min(total, limit)
	}
	if newer {
		return max(0, anchor-limit), anchor
	}
	start := anchor + 1
	return start, min(total, start+limit)
}

// MatchesLabels requires every selected label part to match some issue label.
func (f IssueFilter) MatchesLabels(labels []string) bool {
	parts := f.Labels
	if f.Label != "" {
		parts = append(slices.Clone(parts), f.Label)
	}
	for _, part := range parts {
		part = strings.ToLower(strings.TrimSpace(part))
		if !slices.ContainsFunc(labels, func(label string) bool { return strings.Contains(label, part) }) {
			return false
		}
	}
	return true
}

func (f IssueFilter) MatchesAgent(lock *IssueLock, runAgent string, liveAgents ...string) bool {
	if f.Agent == "" {
		return true
	}
	part := strings.ToLower(strings.TrimSpace(f.Agent))
	matches := func(name string) bool { return strings.Contains(strings.ToLower(name), part) }
	if lock != nil && (matches(IssueWorkerLabel(lock)) || matches(lock.Session().AgentLabel())) {
		return true
	}
	return runAgent != "" && (matches(runAgent) || matches(IssueRunLabel(runAgent))) ||
		slices.ContainsFunc(liveAgents, matches)
}

// ObserveListWork derives row display fields from the same worker as the view.
func (v *Issue) ObserveListWork() {
	if v.View == IssueViewClosed && v.ClosedBy == "" {
		v.ClosedBy = v.Closer
	}

	v.ObserveWorker()
	if lock := v.Lock; lock != nil && v.View == IssueViewInProgress {
		v.LeaseExpiresAt = new(lock.ExpiresAt)
		v.LeaseSeconds = int64(max(0, lock.ExpiresAt.Sub(lock.AcquiredAt)) / time.Second)
	}
}

// ObserveWorker projects the same agent and idle time on list rows and details.
// The actor of an active run takes precedence over an earlier claim.
func (v *Issue) ObserveWorker() {
	lock := v.Lock
	if lock == nil && v.View != IssueViewInProgress {
		lock = v.LastWorker
	}
	if lock == nil {
		v.Agent, v.Host = uplinkDisplay(v.RunAgent, "")
		return
	}
	v.Agent, v.Host = lock.workerDisplay()
	if v.View != IssueViewIdle {
		return
	}
	end := lock.WorkEndedAt()
	v.IdleSince = &end
	v.WorkedSeconds = int64(max(0, end.Sub(lock.AcquiredAt)) / time.Second)
}

func (f IssueFilter) MatchesState(state string) bool {
	return f.State == "" || f.State == "all" || f.State == state
}

// ListWordsMatch requires every query word to occur in at least one field.
func ListWordsMatch(query string, fields ...string) bool {
	for range UnmatchedListWords(ListWords(query), fields...) {
		return false
	}
	return true
}

func ListWords(query string) []string {
	return strings.Fields(strings.ToLower(query))
}

// UnmatchedListWords yields each folded word absent from every field.
func UnmatchedListWords(words []string, fields ...string) iter.Seq[string] {
	return func(yield func(string) bool) {
		if len(words) == 0 {
			return
		}
		for i, field := range fields {
			fields[i] = strings.ToLower(field)
		}
		for _, word := range words {
			if !slices.ContainsFunc(fields, func(field string) bool { return strings.Contains(field, word) }) && !yield(word) {
				return
			}
		}
	}
}
