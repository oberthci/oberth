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
		name   string
		state  IssueState
		status string
		lock   *IssueLock
		run    bool
		want   string
	}{
		{"closed", IssueClosed, "review", live, true, "closed"},
		{"review", IssueOpen, "review", live, true, "review"},
		{"blocked", IssueOpen, "waiting", live, true, "blocked"},
		{"merged", IssueOpen, "merged", live, true, "merged"},
		{"released", IssueOpen, "released", live, true, "merged"},
		{"claim", IssueOpen, "", live, false, "working"},
		{"run", IssueOpen, "", nil, true, "working"},
		{"ended claim with live run", IssueOpen, "", ended, true, "working"},
		{"expired", IssueOpen, "", &IssueLock{ExpiresAt: now}, false, "idle"},
		{"ended", IssueOpen, "", ended, false, "idle"},
		{"historical", IssueOpen, "", migrated, false, "idle"},
		{"unclaimed", IssueOpen, "", nil, false, "backlog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			issue := Issue{State: tc.state, WorkStatus: IssueWorkStatus(tc.status), Lock: tc.lock, RunLive: tc.run}
			if tc.status == "merged" || tc.status == "released" {
				issue.WorkStatus = IssueReview
				issue.Delivery = tc.status
			}
			if got := issue.WorkspaceView(now); got != tc.want {
				t.Fatalf("view=%s want %s", got, tc.want)
			}
		})
	}
}

func TestIssueAuthoredFactsAndRemovedFields(t *testing.T) {
	for _, status := range []IssueWorkStatus{"todo", "active", "working", "idle", "merged", "released", "blocked", "closed", "backlog"} {
		if err := (IssuePatch{ID: 1, WorkStatus: &status}).Validate(); err == nil {
			t.Fatalf("derived or removed status is writable: %s", status)
		}
	}
	for _, status := range []IssueWorkStatus{"", IssueReview, IssueWaiting} {
		p := IssuePatch{ID: 1, WorkStatus: &status}
		if status == IssueWaiting {
			p.WaitingReason = new("Needs input")
		}
		if err := p.Validate(); err != nil {
			t.Fatal(status, err)
		}
	}
	for _, value := range []any{Issue{}, IssueFilter{}, IssueCounts{}} {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		for _, field := range []string{"todo", "active", "stale", "stale_active", "waiting", "landed"} {
			if strings.Contains(string(raw), `"`+field+`":`) {
				t.Fatalf("retired field %s in %s", field, raw)
			}
		}
	}
}

func TestIssueCountsMatchViews(t *testing.T) {
	c := IssueCounts{}
	for _, view := range []string{"working", "review", "blocked", "idle", "merged", "backlog", "closed"} {
		c.CountIssue(view, "", 1)
	}
	c.CountIssue("merged", "released", 1)
	for view, count := range map[string]int{"working": c.Working, "review": c.Review, "blocked": c.Blocked, "idle": c.Idle, "merged": c.Merged, "backlog": c.Backlog, "closed": c.Closed} {
		if count != c.Views[view] {
			t.Fatalf("%s count=%d view=%d", view, count, c.Views[view])
		}
	}
	if c.Merged != 2 || c.Released != 1 || c.Open != 7 || c.Closed != 1 {
		t.Fatal(c)
	}
}
