package model

import (
	"testing"
	"time"
)

func TestIssueViewPartition(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, state := range []IssueState{IssueOpen, IssueClosed} {
		for _, status := range []IssuePriority{IssueHigh, IssueBacklog} {
			checkIssueViewClaims(t, state, status, now)
		}
	}
}

func checkIssueViewClaims(t *testing.T, state IssueState, status IssuePriority, now time.Time) {
	t.Helper()
	for _, claim := range []string{"live", "ended", "expired", "recent", "never"} {
		for _, migrated := range []bool{false, true} {
			lock := partitionLock(claim, migrated, now)
			want := expectedIssueView(state, status, claim, migrated)
			if got := (Issue{State: state, Priority: status, Lock: lock}).WorkspaceView(now); got != want {
				t.Fatalf("%s/%s/%s/migrated=%v: %s want %s", state, status, claim, migrated, got, want)
			}
		}
	}
}

func partitionLock(claim string, migrated bool, now time.Time) *IssueLock {
	if claim == "never" {
		return nil
	}
	lock := &IssueLock{ExpiresAt: now.Add(time.Hour), Migrated: migrated}
	end := now.Add(-3 * time.Hour)
	switch claim {
	case "ended":
		lock.EndedAt = &end
	case "expired":
		lock.ExpiresAt = end
	case "recent":
		at := now.Add(-time.Hour)
		lock.EndedAt = &at
	}
	if migrated {
		lock.EndedAt = &end
	}
	return lock
}

func expectedIssueView(state IssueState, status IssuePriority, claim string, migrated bool) string {
	if state == IssueClosed {
		return "closed"
	}
	if claim == "live" && !migrated {
		return "in-progress"
	}
	if status == IssueBacklog {
		return "backlog"
	}
	if claim != "never" {
		return "idle"
	}
	return "todo"
}

func TestIssueDefaultViewExplicitBacklog(t *testing.T) {
	for _, tc := range []struct {
		name            string
		filter          IssueFilter
		backlog, active bool
	}{
		{name: "default", active: true},
		{name: "requested", filter: IssueFilter{Priority: "backlog"}, backlog: true, active: true},
		{name: "mixed", filter: IssueFilter{Priority: "high,backlog"}, backlog: true, active: true},
		{name: "low", filter: IssueFilter{Priority: "low"}, active: true},
		{name: "none", filter: IssueFilter{Priority: "none"}, active: true},
		{name: "open", filter: IssueFilter{View: IssueViewOpen, Priority: "backlog"}, active: true},
		{name: "idle", filter: IssueFilter{View: IssueViewIdle, Priority: "backlog"}},
		{name: "in-progress", filter: IssueFilter{View: IssueViewInProgress, Priority: "backlog"}, active: true},
		{name: "all", filter: IssueFilter{State: "all"}, backlog: true, active: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.filter.MatchesView(IssueViewBacklog) != tc.backlog || tc.filter.MatchesView(IssueViewInProgress) != tc.active {
				t.Fatal("default view did not respect explicit backlog selection", tc.filter)
			}
		})
	}
}
