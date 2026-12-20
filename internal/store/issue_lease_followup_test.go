package store

import (
	"fmt"
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"strings"
	"testing"
	"time"
)

func TestDeleteIssueUsesWorkHolder(t *testing.T) {
	for _, kind := range []string{"same-owner-other-agent", "ended", "admin", "admin-no-reason", "run"} {
		t.Run(kind, func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			holder := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "lane", Host: "node"}}
			requireOK(t, s.ChangeIssueLock(t.Context(), holder, stateport.IssueLockRequest{ID: v.ID, Owner: holder.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}, SessionRef: "bridge-session"}))
			other := stateport.Action{Actor: "other"}
			ctx := t.Context()
			want := publicerr.Code("")
			switch kind {
			case "same-owner-other-agent":
				other.Actor = holder.Actor
				want = publicerr.Conflict
			case "ended":
				ctx = stateport.WithSessionEnds(ctx, leaseSessionEnd{now})
			case "admin":
				other.Caller = actor.Actor{Identity: other.Actor, Admin: true}
				other.Reason = "delete abandoned task"
			case "admin-no-reason":
				other.Caller = actor.Actor{Identity: other.Actor, Admin: true}
				want = publicerr.Conflict
			case "run":
				r, _ := accepted(t, s, "delete-live")
				_, err := s.writer.ExecContext(ctx, `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor',?,'$.trigger','branch') WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", v.ID), holder.Actor, r.ID)
				requireOK(t, err)
				now = now.Add(2 * time.Hour)
				want = publicerr.Conflict
			}
			err := s.DeleteIssue(ctx, other, stateport.IssueClose{ID: v.ID, Revision: v.Revision})
			if want != "" {
				requireCode(t, err, want)
			} else {
				requireOK(t, err)
			}
			if kind == "admin" {
				var details string
				requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT details FROM audit WHERE action='issue.delete' ORDER BY id DESC LIMIT 1`).Scan(&details))
				if !strings.Contains(details, other.Reason) {
					t.Fatal("administrator deletion reason missing from audit", details)
				}
			}
		})
	}
}

func TestIssueLeaseSameLabelsKeepOwnerSetsSeparate(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	one, two := manualIssue(t, s), manualIssue(t, s)
	claim := func(v model.Issue, owner string) {
		requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: owner}, stateport.IssueLockRequest{ID: v.ID, Owner: owner, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}))
	}
	claim(one, "operator")
	now = now.Add(10 * time.Minute)
	claim(two, "other")
	first, err := s.Issue(t.Context(), one.ID)
	requireOK(t, err)
	if !first.Lock.ExpiresAt.Equal(now.Add(50 * time.Minute)) {
		t.Error("another owner's claim renewed first lease", first.Lock)
	}
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "in-progress", Workspace: true, Limit: 20})
	requireOK(t, err)
	if page.Workspace.Counts.Agents != 2 || len(page.LeaseAgents) != 2 {
		t.Error("different owners counted as one agent", page.Workspace)
	}
	r, _ := accepted(t, s, "owner-set")
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor','operator','$.trigger','branch') WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", one.ID), r.ID)
	requireOK(t, err)
	now = now.Add(2 * time.Hour)
	second, err := s.Issue(t.Context(), two.ID)
	requireOK(t, err)
	if second.Lock.Live(now) || second.Lock.RunLive {
		t.Fatal("another owner's run kept lease live", second.Lock)
	}
	page, err = s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{View: "in-progress", Workspace: true, Limit: 20})
	requireOK(t, err)
	if page.Total != 1 || page.Workspace.Counts.Views[model.IssueViewInProgress] != 1 {
		t.Fatal("working set crossed owner", page)
	}
}

func TestIssueLeaseRelatedMembersExcludeOtherOwners(t *testing.T) {
	s := testStore(t)
	one, two := manualIssue(t, s), manualIssue(t, s)
	for i, v := range []model.Issue{one, two} {
		owner := []string{"holder", "other"}[i]
		requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: owner}, stateport.IssueLockRequest{ID: v.ID, Owner: owner, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}))
	}
	_, err := s.writer.ExecContext(t.Context(), `UPDATE issues SET upstream='private',repo='',value=json_set(value,'$.upstream','private','$.repo','') WHERE id=?`, two.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issue_leases SET value=json_set(value,'$.expires_at','invalid') WHERE issue_id=?`, two.ID)
	requireOK(t, err)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	if _, err = s.ScopedIssue(t.Context(), scope, one.ID); err != nil {
		t.Fatal("another owner's session reached decoder", err)
	}
	if _, err = s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"private"}}, two.ID); err == nil {
		t.Fatal("invalid timestamp fixture did not reach decoder")
	}
}
