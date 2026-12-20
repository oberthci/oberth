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

func TestIssueLeaseHourAndForeignNotes(t *testing.T) {
	s := testStore(t)
	v := manualIssue(t, s)
	a := stateport.Action{Actor: "holder"}
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor}))
	got, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if got.Lock.ExpiresAt.Sub(got.Lock.AcquiredAt) != time.Hour {
		t.Fatal("work lease must last one hour", got.Lock)
	}
	_, err = s.UpdateIssue(t.Context(), stateport.Action{Actor: "reviewer"}, model.IssuePatch{ID: v.ID, Body: new("review note")})
	requireOK(t, err)
}

func TestIssueLeaseSessionSetAndTakeover(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	first, second := manualIssue(t, s), manualIssue(t, s)
	session := model.IssueSession{Agent: "lane-1", Host: "node"}
	a := stateport.Action{Actor: "shared", IssueSession: session}
	claim := func(id int64, agent string, takeover bool, action stateport.Action) error {
		return s.ChangeIssueLock(t.Context(), action, stateport.IssueLockRequest{ID: id, Owner: action.Actor, Agent: agent, Takeover: takeover, Display: model.IssueLockDisplay{Host: "node"}})
	}
	requireOK(t, claim(first.ID, session.Agent, false, a))
	now = now.Add(20 * time.Minute)
	requireOK(t, claim(second.ID, session.Agent, false, a))
	one, err := s.Issue(t.Context(), first.ID)
	requireOK(t, err)
	two, err := s.Issue(t.Context(), second.ID)
	requireOK(t, err)
	if !one.Lock.ExpiresAt.Equal(two.Lock.ExpiresAt) {
		t.Fatal("claim did not renew set")
	}
	other := stateport.Action{Actor: a.Actor, IssueSession: model.IssueSession{Agent: "lane-2", Host: "node"}}
	err = s.ChangeIssueLock(t.Context(), other, stateport.IssueLockRequest{ID: first.ID, Owner: other.Actor, Agent: other.IssueSession.Agent, Display: model.IssueLockDisplay{Host: "node"}, Release: true})
	requireCode(t, err, publicerr.Conflict)
	before := one.Lock.ExpiresAt
	now = now.Add(10 * time.Minute)
	_, err = s.UpdateIssue(t.Context(), other, model.IssuePatch{ID: first.ID, Body: new("review")})
	requireOK(t, err)
	one, err = s.Issue(t.Context(), first.ID)
	requireOK(t, err)
	if one.Lock.ExpiresAt != before {
		t.Fatal("foreign note renewed holder")
	}
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: first.ID})
	requireOK(t, err)
	two, err = s.Issue(t.Context(), second.ID)
	requireOK(t, err)
	if two.Lock.ExpiresAt != now.Add(time.Hour) {
		t.Fatal("holder write did not renew set")
	}
	now = now.Add(10 * time.Minute)
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: first.ID})
	requireOK(t, err)
	two, err = s.Issue(t.Context(), second.ID)
	requireOK(t, err)
	if two.Lock.ExpiresAt != now.Add(time.Hour) {
		t.Fatal("unchanged holder update did not renew set")
	}
	requireCode(t, claim(first.ID, "lane-2", true, other), publicerr.Forbidden)
	other.Caller = actor.Actor{Identity: a.Actor, Admin: true}
	requireCode(t, claim(first.ID, "lane-2", true, other), publicerr.Forbidden)
	other.Reason = "review takeover"
	requireOK(t, claim(first.ID, "lane-2", true, other))
	var details string
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT details FROM audit WHERE action='issue.lock' ORDER BY id DESC LIMIT 1`).Scan(&details))
	if !strings.Contains(details, "review takeover") || !strings.Contains(details, "lane-2") {
		t.Fatal("takeover not audited", details)
	}
	now = now.Add(time.Hour)
	err = s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: first.ID, Owner: a.Actor, Agent: a.IssueSession.Agent, Display: model.IssueLockDisplay{Host: "node"}, Release: true})
	requireOK(t, err)
}

func TestIssueLeaseRunLivenessReadOnlyAndPaging(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	a := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "lane", Host: "node"}}
	one, two := manualIssue(t, s), manualIssue(t, s)
	for _, v := range []model.Issue{one, two} {
		requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}))
		_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID})
		requireOK(t, err)
	}
	r, _ := accepted(t, s, "lease-run")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor',?,'$.trigger','branch') WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", one.ID), a.Actor, r.ID)
	requireOK(t, err)
	now = now.Add(2 * time.Hour)
	head := independentHead(t, s.readers)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "in-progress", Workspace: true, State: "open", Limit: 1})
	requireOK(t, err)
	assertLeaseRunPage(t, page, r.ID)
	if page.Workspace.Counts.Views[model.IssueViewInProgress] != 2 {
		t.Fatal("workspace working count", page.Workspace)
	}
	got, err := s.ScopedIssue(t.Context(), scope, two.ID)
	requireOK(t, err)
	if !got.Lock.Live(now) || got.Lock.SecondsLeft != 0 {
		t.Fatal("run extended timestamp instead of live observation", got.Lock)
	}
	foreign := a
	foreign.IssueSession.Agent = "other"
	err = s.ChangeIssueLock(t.Context(), foreign, stateport.IssueLockRequest{ID: two.ID, Owner: foreign.Actor, Agent: foreign.IssueSession.Agent, Display: model.IssueLockDisplay{Host: "node"}, Release: true})
	requireCode(t, err, publicerr.Conflict)
	if independentHead(t, s.readers) != head {
		t.Fatal("read or refusal wrote audit")
	}
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed' WHERE id=?`, r.ID)
	requireOK(t, err)
	page, err = s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "in-progress", Limit: 20})
	requireOK(t, err)
	if page.Total != 0 {
		t.Fatal("terminal run kept expired lease live", page)
	}
}

// A lock shows a run only for an issue that run covers. The session's run
// still keeps its other claims live, and another label shares nothing (#2614).
func TestIssueLockShowsOnlyACoveringRun(t *testing.T) {
	s := testStore(t)
	covered, sibling, labelled := manualIssue(t, s), manualIssue(t, s), manualIssue(t, s)
	lock := func(id int64, agent string) model.IssueLock {
		a := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: agent, Host: "node"}}
		requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: id, Owner: a.Actor, Agent: agent, Display: model.IssueLockDisplay{Host: "node", Vendor: "claude"}}))
		got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, id)
		requireOK(t, err)
		return *got.Lock
	}
	lock(covered.ID, "lane")
	r, _ := accepted(t, s, "covering-run")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor','operator','$.trigger','branch') WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", covered.ID), r.ID)
	requireOK(t, err)
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, covered.ID)
	requireOK(t, err)
	requireLockRun(t, *got.Lock, model.IssueLock{RunLive: true, RunID: r.ID, Agent: "lane"}, "covering run not shown")
	requireLockRun(t, lock(sibling.ID, "lane"), model.IssueLock{RunLive: true, Agent: "lane"}, "unrelated run of the session shown on its lock")
	requireLockRun(t, lock(labelled.ID, "helper-a"), model.IssueLock{Agent: "helper-a"}, "label lost or another label's run attached")
}

func requireLockRun(t *testing.T, lock, want model.IssueLock, why string) {
	t.Helper()
	if lock.RunLive != want.RunLive || lock.RunID != want.RunID || want.RunID == "" && lock.RunState != "" || lock.Agent != want.Agent || lock.Owner != "operator" || lock.Host != "node" || lock.Vendor != "claude" {
		t.Fatal(why, lock)
	}
}

// The listed issue is the session's sibling: the run keeps it live without
// showing on it; the session's agent row still names the run (#2614).
func assertLeaseRunPage(t *testing.T, page stateport.IssuePage, run string) {
	if page.Total != 2 || len(page.Issues) != 1 || page.Counts.Views[model.IssueViewInProgress] != 2 || page.Issues[0].Lock == nil || !page.Issues[0].Lock.RunLive || page.Issues[0].Lock.RunID != "" {
		t.Fatal("live run did not keep set working before paging", page)
	}
	for _, row := range page.LeaseAgents {
		if row.RunID != run {
			t.Fatal("agent row lost the session's covering run", row)
		}
	}
}

func TestIssueLeaseScopeDoesNotDecodeUnrelatedLocksOrRevealRun(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	first, second, unrelated := manualIssue(t, s), manualIssue(t, s), manualIssue(t, s)
	a := stateport.Action{Actor: "operator"}
	for _, id := range []int64{first.ID, second.ID} {
		requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: id, Owner: a.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}))
	}
	r, _ := accepted(t, s, "scope-run")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=? WHERE id=?`, fmt.Sprintf("refs/heads/fix/%d-work", first.ID), r.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET upstream='private',repo='',value=json_set(value,'$.upstream','private','$.repo','') WHERE id=?`, second.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE issues SET upstream='hidden',value=json_set(value,'$.upstream','hidden') WHERE id=?`, unrelated.ID)
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `INSERT INTO issue_leases(issue_id,value,released,observed) VALUES(?, '{"agent":123,"host":"other","expires_at":"invalid"}',0,1)`, unrelated.ID)
	requireOK(t, err)
	if _, err = s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"hidden"}}, unrelated.ID); err == nil {
		t.Fatal("corruption fixture did not reach lease decoder")
	}
	now = now.Add(2 * time.Hour)
	scope := stateport.IssueScope{Upstreams: []string{"private"}}
	got, err := s.ScopedIssue(t.Context(), scope, second.ID)
	requireOK(t, err)
	if got.Lock == nil || !got.Lock.Live(now) || got.Lock.RunID != "" || got.Lock.RunState != "" {
		t.Fatal("lease liveness lost or private run leaked", got.Lock)
	}
	page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{View: "in-progress", Limit: 20})
	requireOK(t, err)
	if page.Total != 1 || page.Issues[0].Lock.RunID != "" {
		t.Fatal("working list scope", page)
	}
	a.IssueSession = model.IssueSession{Agent: "lane", Host: "node"}
	err = s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: second.ID, Owner: a.Actor, Agent: a.IssueSession.Agent, Display: model.IssueLockDisplay{Host: a.IssueSession.Host}, Release: true})
	requireOK(t, err)
	requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: second.ID, Owner: a.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}))
}

type leaseSessionEnd struct{ at time.Time }

func (e leaseSessionEnd) Ended(string) *time.Time { return &e.at }

func TestIssueLeaseCoordinatorRunMappingsAndSessionEnd(t *testing.T) {
	for _, mapping := range []string{"multi-issue", "repository", "branch"} {
		t.Run(mapping, func(t *testing.T) {
			s := testStore(t)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			other := manualIssue(t, s)
			r, _ := accepted(t, s, "mapped-run")
			q, ref := mappedIssueLease(t, s, leaseRunMapping{kind: mapping, issue: other, leading: v.ID, run: r})
			requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "operator"}, q))
			_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "lane"}}, model.IssuePatch{ID: other.ID})
			requireOK(t, err)
			_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=? WHERE id=?`, ref, r.ID)
			requireOK(t, err)
			now = now.Add(2 * time.Hour)
			scope := stateport.IssueScope{Upstreams: []string{"origin"}}
			before := independentHead(t, s.readers)
			got, err := s.ScopedIssue(t.Context(), scope, other.ID)
			requireOK(t, err)
			if got.Lock == nil || !got.Lock.Live(now) || got.Lock.RunID != r.ID {
				t.Fatal("mapping did not select live run", got.Lock)
			}
			ended := stateport.WithSessionEnds(t.Context(), leaseSessionEnd{now})
			got, err = s.ScopedIssue(ended, scope, other.ID)
			requireOK(t, err)
			if got.Lock.Live(now) {
				t.Fatal("ended session still live", got.Lock)
			}
			page, err := s.ScopedIssues(ended, scope, model.IssueFilter{View: "in-progress", Limit: 20})
			requireOK(t, err)
			wantWorking := 0
			if mapping == "multi-issue" {
				wantWorking = 2
			}
			if page.Total != wantWorking || len(page.LeaseAgents) != 0 {
				t.Fatal("ended session working/stale observation differs", page)
			}
			if independentHead(t, s.readers) != before {
				t.Fatal("session read wrote durable state")
			}
			// The ended lane no longer fences an unreasoned coordinator status write.
			_, err = s.UpdateIssue(ended, stateport.Action{Actor: "coordinator"}, model.IssuePatch{ID: other.ID})
			requireOK(t, err)
		})
	}
}

func TestIssueLeaseWorkspaceDistinctAgentsAndStaleDelay(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	root, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueMilestone, Title: "root", Upstream: "origin"})
	requireOK(t, err)
	child, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueMilestone, Title: "child", Upstream: "origin", Milestones: []int64{root.ID}})
	requireOK(t, err)
	for i, parent := range []int64{root.ID, child.ID} {
		v := manualIssue(t, s)
		host := fmt.Sprintf("node-%d", i)
		a := stateport.Action{Actor: "operator", IssueSession: model.IssueSession{Agent: "lane", Host: host}}
		requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor, Agent: "lane", Display: model.IssueLockDisplay{Host: host}}))
		_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Milestones: []int64{parent}})
		requireOK(t, err)
	}
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	page, err := s.ScopedIssues(t.Context(), scope, model.IssueFilter{Workspace: true, Limit: 20})
	requireOK(t, err)
	if page.Workspace.Counts.Views[model.IssueViewInProgress] != 2 || page.Workspace.Counts.Agents != 1 || len(page.LeaseAgents) != 1 {
		t.Fatal("set counted as multiple agents", page.Workspace)
	}
	checkMilestoneLeaseAgents(t, page.Workspace, root.ID)
	now = now.Add(2 * time.Hour)
	page, err = s.ScopedIssues(t.Context(), scope, model.IssueFilter{Workspace: true, Limit: 20})
	requireOK(t, err)
	if page.Counts.Idle != 2 || page.Total != 2 {
		t.Fatal("expired active lease became stale too soon", page)
	}
	now = now.Add(time.Hour + time.Second)
	page, err = s.ScopedIssues(t.Context(), scope, model.IssueFilter{Limit: 20})
	requireOK(t, err)
	if page.Counts.Idle != 2 || page.Total != 2 {
		t.Fatal("expired active leases did not become stale", page)
	}
}

type leaseRunMapping struct {
	kind    string
	issue   model.Issue
	leading int64
	run     stateport.Run
}

func mappedIssueLease(t *testing.T, s *Store, mapping leaseRunMapping) (stateport.IssueLockRequest, string) {
	q := stateport.IssueLockRequest{ID: mapping.issue.ID, Owner: "operator", Agent: "lane", SessionRef: "bridge-session"}
	ref := fmt.Sprintf("refs/heads/fix/%d-%d-backout", mapping.leading, mapping.issue.ID)
	if mapping.kind != "multi-issue" {
		// The run remains in origin/team/repo, while the issue belongs to another repository.
		_, err := s.writer.ExecContext(t.Context(), `UPDATE issues SET repo='origin/team/other',value=json_set(value,'$.repo','origin/team/other') WHERE id=?`, mapping.issue.ID)
		requireOK(t, err)
		ref = "refs/heads/backout"
		if mapping.kind == "repository" {
			q.Repos = []string{mapping.run.Repo}
		} else {
			q.Branches = []string{mapping.run.Repo + ":backout"}
		}
	}
	return q, ref
}

func checkMilestoneLeaseAgents(t *testing.T, workspace *model.IssueWorkspace, root int64) {
	for _, m := range workspace.Milestones {
		if m.ID == root && (m.Counts.Views[model.IssueViewInProgress] != 2 || m.Counts.Agents != 1) {
			t.Fatal("parent double counted agent", m)
		}
	}

}

func TestIssueLeaseClosedRecordsNeverFenceCoordinator(t *testing.T) {
	for _, operation := range []string{"reopen", "delete"} {
		t.Run(operation, func(t *testing.T) {
			s := testStore(t)
			v := manualIssue(t, s)
			requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "holder"}, stateport.IssueLockRequest{ID: v.ID, Owner: "holder", Agent: "closed-lane"}))
			_, err := s.writer.ExecContext(t.Context(), `UPDATE issues SET state='closed',value=json_set(value,'$.state','closed') WHERE id=?`, v.ID)
			requireOK(t, err)
			v, err = s.UpdateIssue(t.Context(), stateport.Action{Actor: "coordinator"}, model.IssuePatch{ID: v.ID})
			requireOK(t, err)
			if v.Lock == nil {
				t.Fatal("closed-lane fixture lost its surviving lease")
			}
			a := stateport.Action{Actor: "coordinator"}
			q := stateport.IssueClose{ID: v.ID, Revision: v.Revision}
			if operation == "reopen" {
				requireOK(t, s.ReopenIssue(t.Context(), a, q))
			} else {
				requireOK(t, s.DeleteIssue(t.Context(), a, q))
			}
		})
	}
}
