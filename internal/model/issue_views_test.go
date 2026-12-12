package model

import (
	"testing"
	"time"
)

func TestIssueViewPartition(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	for _, state := range []IssueState{IssueOpen, IssueClosed} {
		for _, status := range []string{"", "waiting", "review", "merged", "released"} {
			checkIssueViewClaims(t, state, status, now)
		}
	}
}

func checkIssueViewClaims(t *testing.T, state IssueState, status string, now time.Time) {
	t.Helper()
	for _, claim := range []string{"live", "ended", "expired", "recent", "never"} {
		for _, migrated := range []bool{false, true} {
			lock := partitionLock(claim, migrated, now)
			want := expectedIssueView(state, status, claim, migrated)
			if got := (Issue{State: state, WorkStatus: IssueWorkStatus(status), Lock: lock}).WorkspaceView(now); got != want {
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

func expectedIssueView(state IssueState, status, claim string, migrated bool) string {
	if state == IssueClosed {
		return "closed"
	}
	if view := map[string]string{"review": "review", "waiting": "blocked", "merged": "merged", "released": "merged"}[status]; view != "" {
		return view
	}
	if claim == "live" && !migrated {
		return "working"
	}
	if claim != "never" {
		return "idle"
	}
	return "backlog"
}

func TestIssueWaitingReason(t *testing.T) {
	legacy := Issue{Kind: IssueManual, Title: "Legacy blocked work", WorkStatus: IssueWaiting}
	if _, err := (IssuePatch{}).ApplyWorkspace(legacy); err == nil {
		t.Fatal("waiting without reason accepted")
	}
	if _, err := (IssuePatch{WaitingReason: new("Needs owner input")}).ApplyWorkspace(legacy); err != nil {
		t.Fatal(err)
	}
	for _, reason := range []string{"", "   ", "line\nbreak", "01234567890123456789012345678901234567890"} {
		if err := (IssuePatch{ID: 1, WorkStatus: new(IssueWaiting), WaitingReason: &reason}).Validate(); err == nil {
			t.Fatalf("accepted reason %q", reason)
		}
	}
	if err := (IssuePatch{ID: 1, WorkStatus: new(IssueWaiting), WaitingReason: new("Needs owner input")}).Validate(); err != nil {
		t.Fatal(err)
	}
	if err := (IssuePatch{ID: 1, WorkStatus: new(IssueWaiting)}).Validate(); err == nil {
		t.Fatal("waiting accepted without reason")
	}
}
