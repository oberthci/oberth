package fake

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// The fake follows the store: a lock shows only a run that covers its issue,
// and extends only that claim past expiry.
func TestIssueLockShowsOnlyACoveringRun(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	repo := "origin/team/repo"
	for id := int64(1); id <= 3; id++ {
		v := model.Issue{ID: id, Revision: 1, Kind: model.IssueManual, Title: "work", State: model.IssueOpen, Upstream: "origin", Repo: repo, CreatedAt: now, UpdatedAt: now, Occurrences: 1}
		if err := f.data.saveIssue(v); err != nil {
			t.Fatal(err)
		}
	}
	lock := func(id int64, agent string) model.IssueLock {
		t.Helper()
		if err := f.ChangeIssueLock(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueLockRequest{ID: id, Owner: "operator", Agent: agent, Display: model.IssueLockDisplay{Host: "node"}}); err != nil {
			t.Fatal(err)
		}
		got, err := f.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, id)
		if err != nil {
			t.Fatal(err)
		}
		return *got.Lock
	}
	initial := lock(1, "lane")
	initial.FromPush = true
	issue := f.data.issues[1]
	issue.Lock = &initial
	f.SeedIssue(issue)
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "covering", Repo: repo, Ref: "refs/heads/fix/1-work", CreatedAt: now, Status: stepmodel.RunRunning}, Origin: model.RunOrigin{RunCause: model.RunCause{Actor: "operator", Trigger: model.TriggerBranch}}})
	requireLockRun(t, lock(1, "lane"), model.IssueLock{RunLive: true, RunID: "covering", Agent: "lane"}, "covering run not shown")
	requireLockRun(t, lock(2, "lane"), model.IssueLock{Agent: "lane"}, "unrelated run of the session shown on its lock")
	requireLockRun(t, lock(3, "helper-a"), model.IssueLock{Agent: "helper-a"}, "label lost or another label's run attached")

	now = now.Add(model.IssueLeaseDuration)
	if renewed := lock(1, "lane"); !renewed.FromPush || !renewed.AcquiredAt.Equal(initial.AcquiredAt) {
		t.Fatal("run-backed lease lost acquisition source", renewed)
	}
	requireExpiredSibling(t, f, 2, now)
	f.SeedRun(stateport.Run{
		RunSummary: stepmodel.RunSummary{ID: "other-run", Repo: repo, Ref: "refs/heads/fix/3-work", CreatedAt: now, Status: stepmodel.RunRunning},
		Origin:     model.RunOrigin{RunCause: model.RunCause{Actor: "other", Trigger: model.TriggerBranch}},
	})
	page, err := f.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Workspace: true, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if page.Counts.Views[model.IssueViewInProgress] != 2 || len(page.LeaseAgents) != 1 || page.Workspace.Counts.Agents != 1 || page.Workspace.Unassigned.Agents != 1 {
		t.Fatalf("another actor's run counted an expired holder: %+v, workspace %+v", page.Counts, page.Workspace)
	}
}

func requireExpiredSibling(t *testing.T, f *Runs, id int64, now time.Time) {
	t.Helper()
	expired, err := f.Issue(t.Context(), id)
	if err != nil || expired.Lock == nil || expired.Lock.Live(now) {
		t.Fatal("expired sibling revived by session renewal", expired.Lock, err)
	}
}

func requireLockRun(t *testing.T, lock, want model.IssueLock, why string) {
	t.Helper()
	if lock.RunLive != want.RunLive || lock.RunID != want.RunID || want.RunID == "" && lock.RunState != "" || lock.Agent != want.Agent || lock.Owner != "operator" || lock.Host != "node" {
		t.Fatal(why, lock)
	}
}

func TestAgentRosterSelectsNewestVisibleRun(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	const visible, hidden = "origin/team/visible", "private/team/hidden"
	for i, repo := range []string{visible, visible, hidden} {
		id := int64(i + 1)
		v := model.Issue{ID: id, Revision: 1, Kind: model.IssueManual, Title: "work", State: model.IssueOpen, Upstream: strings.SplitN(repo, "/", 2)[0], Repo: repo, CreatedAt: now, UpdatedAt: now}
		if err := f.data.saveIssue(v); err != nil {
			t.Fatal(err)
		}
		q := stateport.IssueLockRequest{ID: id, Owner: "operator", Agent: "lane", Display: model.IssueLockDisplay{Host: "node"}}
		if err := f.ChangeIssueLock(t.Context(), stateport.Action{Actor: "operator"}, q); err != nil {
			t.Fatal(err)
		}
	}
	seed := func(issue int64, id, repo, step string) {
		now = now.Add(time.Minute)
		f.SeedRun(stateport.Run{
			RunSummary: stepmodel.RunSummary{ID: id, Repo: repo, Ref: fmt.Sprintf("refs/heads/fix/%d-work", issue), CreatedAt: now, Status: stepmodel.RunRunning,
				Steps: []stepmodel.RunStep{{Path: step, Name: step, Status: stepmodel.StepHeld}}},
			Origin: model.RunOrigin{RunCause: model.RunCause{Actor: "operator", Trigger: model.TriggerBranch}},
		})
	}
	seed(2, "older-run", visible, "plan")
	seed(1, "newer-run", visible, "verify")
	seed(3, "hidden-run", hidden, "publish")
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	page, err := f.ScopedIssues(t.Context(), scope, model.IssueFilter{Workspace: true, Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	rows := model.OnlineAgents(page.LeaseAgents, true).Rows
	if len(rows) != 1 || len(rows[0].Issues) != 2 || rows[0].RunID != "newer-run" || rows[0].RunState != "held" || rows[0].Step != "verify" {
		t.Fatalf("want newest visible run on the lower issue ID: %+v", rows)
	}
}
