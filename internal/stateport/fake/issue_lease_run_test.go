package fake

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

// The fake follows the store: a lock shows only a run that covers its issue,
// while the session's run still keeps its other claims live (#2614).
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
	lock(1, "lane")
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "covering", Repo: repo, Ref: "refs/heads/fix/1-work", CreatedAt: now, Status: stepmodel.RunRunning}, Origin: model.RunOrigin{RunCause: model.RunCause{Actor: "operator", Trigger: model.TriggerBranch}}})
	requireLockRun(t, lock(1, "lane"), model.IssueLock{RunLive: true, RunID: "covering", Agent: "lane"}, "covering run not shown")
	requireLockRun(t, lock(2, "lane"), model.IssueLock{RunLive: true, Agent: "lane"}, "unrelated run of the session shown on its lock")
	requireLockRun(t, lock(3, "helper-a"), model.IssueLock{Agent: "helper-a"}, "label lost or another label's run attached")
}

func requireLockRun(t *testing.T, lock, want model.IssueLock, why string) {
	t.Helper()
	if lock.RunLive != want.RunLive || lock.RunID != want.RunID || want.RunID == "" && lock.RunState != "" || lock.Agent != want.Agent || lock.Owner != "operator" || lock.Host != "node" {
		t.Fatal(why, lock)
	}
}
