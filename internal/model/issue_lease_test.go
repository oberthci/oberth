package model

import (
	"github.com/oberthci/oberth/internal/publicerr"
	"strings"
	"testing"
	"time"
)

func TestIssueLeaseRunRequiresHolderBranchRepoAndTime(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	issue := Issue{ID: 12, Repo: "origin/team/repo", Lock: &IssueLock{Agent: "lane", Owner: "shared", AcquiredAt: at}}
	run := IssueLeaseRun{ID: "run", Repo: issue.Repo, Ref: "refs/heads/fix/12-work", Actor: "shared", Trigger: "branch", State: "queued", CreatedAt: at}
	if !run.Keeps(issue) {
		t.Fatal("holder push not recognized")
	}
	for _, change := range []func(*IssueLeaseRun){func(r *IssueLeaseRun) { r.Repo = "private/team/repo" }, func(r *IssueLeaseRun) { r.Actor = "other" }, func(r *IssueLeaseRun) { r.Ref = "refs/heads/fix/123-work" }, func(r *IssueLeaseRun) { r.Ref = "refs/tags/fix/12-work" }, func(r *IssueLeaseRun) { r.Trigger = "schedule" }, func(r *IssueLeaseRun) { r.CreatedAt = at.Add(-time.Nanosecond) }, func(r *IssueLeaseRun) { r.State = "passed" }} {
		other := run
		change(&other)
		if other.Keeps(issue) {
			t.Fatal("unrelated run kept lease", other)
		}
	}

	lock := IssueLock{Agent: strings.Repeat("a", 24), ExpiresAt: at.Add(time.Hour)}
	if publicerr.CheckMessage(publicerr.Classify(lock.Conflict(at)).Reason(), 40) != nil {
		t.Fatal("lease reason too long")
	}
	if !lock.Live(at.Add(time.Hour-time.Nanosecond)) || lock.Live(at.Add(time.Hour)) || lock.Remaining(at.Add(time.Hour-time.Nanosecond)) != 1 {
		t.Fatal("lease expiry boundary")
	}
}

func TestIssueLeaseCoordinatorBranchAndStale(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	v := Issue{ID: 2211, Repo: "origin/team/repo", State: IssueOpen, WorkStatus: IssueActive, Lock: &IssueLock{Owner: "holder", AcquiredAt: at, ExpiresAt: at.Add(time.Hour)}}
	r := IssueLeaseRun{Repo: v.Repo, Ref: "refs/heads/fix/2210-2211-backout-issuer", Actor: "holder", Trigger: "branch", State: "running", CreatedAt: at}
	if !r.Keeps(v) {
		t.Error("second leading issue number must keep lease")
	}
	r.Ref = "refs/heads/fix/2210-slug-2211"
	if r.Keeps(v) {
		t.Error("issue number in slug must not keep lease")
	}
	w := IssueWindows{Active: time.Hour}
	if w.Stale(v, at.Add(2*time.Hour)) {
		t.Error("expired lease becomes stale only after two hours idle")
	}
	if !w.Stale(v, at.Add(3*time.Hour+time.Nanosecond)) {
		t.Error("expired active lease must become stale")
	}
}

func TestIssueLeaseExplicitMappingsAndEndedRun(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	v := Issue{ID: 1, Repo: "origin/team/first", Lock: &IssueLock{Owner: "holder", AcquiredAt: at, ExpiresAt: at.Add(time.Hour), Repos: []string{"origin/team/second"}, Branches: []string{"origin/team/third:work"}}}
	r := IssueLeaseRun{Actor: "holder", Trigger: "branch", State: "held", CreatedAt: at, Repo: "origin/team/second", Ref: "refs/heads/arbitrary"}
	if !r.Keeps(v) {
		t.Fatal("explicit repository ignored")
	}
	r.Repo = "origin/team/third"
	r.Ref = "refs/heads/work"
	if !r.Keeps(v) {
		t.Fatal("explicit branch ignored")
	}
	r.Ref = "refs/heads/other"
	if r.Keeps(v) {
		t.Fatal("branch mapping widened to whole repository")
	}
	r.Ref = "refs/heads/work"
	v.Lock.EndedAt = &at
	v.Lock.RunLive = true
	if r.Keeps(v) || v.Lock.Live(at) {
		t.Fatal("ended session kept live by run")
	}
}
