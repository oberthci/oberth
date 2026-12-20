package model

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestDerivedIssueState(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	live := &IssueLock{ExpiresAt: now.Add(time.Hour)}
	ended := &IssueLock{ExpiresAt: now, EndedAt: &now}
	migrated := &IssueLock{ExpiresAt: now, Migrated: true, EndedAt: &now}
	for _, tc := range []struct {
		name     string
		state    IssueState
		priority IssuePriority
		lock     *IssueLock
		run      bool
		want     string
	}{
		{"closed", IssueClosed, IssueBacklog, live, true, "closed"},
		{"backlog", IssueOpen, IssueBacklog, nil, false, "backlog"},
		{"live backlog", IssueOpen, IssueBacklog, live, false, "in-progress"},
		{"claim", IssueOpen, "", live, false, "in-progress"},
		{"run", IssueOpen, "", nil, true, "in-progress"},
		{"ended claim with live run", IssueOpen, "", ended, true, "in-progress"},
		{"expired", IssueOpen, "", &IssueLock{ExpiresAt: now}, false, "idle"},
		{"ended", IssueOpen, "", ended, false, "idle"},
		{"historical", IssueOpen, "", migrated, false, "idle"},
		{"unclaimed", IssueOpen, "", nil, false, "todo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issue := Issue{State: tc.state, Priority: tc.priority, Lock: tc.lock, RunLive: tc.run}
			if got := issue.WorkspaceView(now); got != tc.want {
				t.Fatalf("view=%s want %s", got, tc.want)
			}
		})
	}
}

func TestIssueAuthoredFactsAndRemovedFields(t *testing.T) {
	for _, value := range []any{Issue{}, IssueFilter{}, IssueCounts{}} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"work_status", "waiting_reason", "waiting_detail", "active", "stale", "stale_active", "waiting", "landed"} {
			if strings.Contains(string(raw), `"`+field+`":`) {
				t.Fatalf("retired field %s in %s", field, raw)
			}
		}
	}
}

func TestIssueCountsMatchViews(t *testing.T) {
	c := IssueCounts{}
	for _, view := range []string{IssueViewInProgress, IssueViewIdle, IssueViewTodo, IssueViewBacklog, IssueViewClosed} {
		c.CountIssue(view, "", 1)
		if c.Views[view] != 1 {
			t.Fatalf("%s count=%d", view, c.Views[view])
		}
	}
	if c.Open != 3 || c.Views[IssueViewOpen] != 3 || c.Closed != 1 {
		t.Fatal(c)
	}
}
