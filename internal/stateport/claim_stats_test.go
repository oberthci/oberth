package stateport

import (
	"github.com/oberthci/oberth/internal/model"
	"testing"
	"time"
)

func TestClaimStatsCompletionMatching(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	member := model.Issue{ID: 1, Repo: "origin/team/repo", Lock: &model.IssueLock{Owner: "holder", Agent: "lane", Host: "node", AcquiredAt: now.Add(-27 * time.Hour), ExpiresAt: now.Add(-25 * time.Hour)}}
	run := model.IssueLeaseRun{ID: "run", Repo: member.Repo, Ref: "refs/heads/fix/1-work", Actor: "holder", Trigger: "branch", CreatedAt: now.Add(-26 * time.Hour)}
	end := now.Add(-23 * time.Hour)
	for _, tc := range []struct {
		name   string
		change func(*model.IssueLeaseRun)
	}{
		{"matching", func(*model.IssueLeaseRun) {}},
		{"other-actor", func(r *model.IssueLeaseRun) { r.Actor = "other" }},
		{"other-repo", func(r *model.IssueLeaseRun) { r.Repo = "hidden/team/repo" }},
		{"other-branch", func(r *model.IssueLeaseRun) { r.Ref = "refs/heads/fix/12-work" }},
		{"other-trigger", func(r *model.IssueLeaseRun) { r.Trigger = "schedule" }},
		{"before-claim", func(r *model.IssueLeaseRun) { r.CreatedAt = member.Lock.AcquiredAt.Add(-time.Nanosecond) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := run
			tc.change(&r)
			ends := map[model.IssueSession]time.Time{}
			ObserveClaimRunEnd(ends, []model.Issue{member}, r, &end)
			out := NewClaimStats()
			if !ObserveClaimStats(&out, *member.Lock, now, ends) {
				t.Fatal("complete evidence became unknown")
			}
			want := 0
			if tc.name == "matching" {
				want = 1
			}
			if out.EndedUnrenewed24h != want {
				t.Fatal("wrong completion matched", tc.name, out)
			}
		})
	}
	// A session's matching run also keeps sibling claims alive, including siblings
	// outside the response scope. Latest finish wins regardless of row order.
	sibling := member.Clone()
	sibling.ID = 2
	ends := map[model.IssueSession]time.Time{}
	for _, at := range []time.Time{end.Add(-time.Hour), end, end.Add(-2 * time.Hour)} {
		ObserveClaimRunEnd(ends, []model.Issue{member, sibling}, run, &at)
	}
	if !ends[member.Lock.Session()].Equal(end) {
		t.Fatal("did not retain latest completion", ends)
	}
	out := NewClaimStats()
	if !ObserveClaimStats(&out, *sibling.Lock, now, ends) || out.EndedUnrenewed24h != 1 {
		t.Fatal("session sibling lost completion", out)
	}
	// Session end is authoritative even when a run completes later.
	sibling.Lock.EndedAt = new(now.Add(-26 * time.Hour))
	out = NewClaimStats()
	ObserveClaimStats(&out, *sibling.Lock, now, ends)
	if out.EndedUnrenewed24h != 0 {
		t.Fatal("completed run extended ended session", out)
	}
	// A lease renewed beyond the run finish ends at its lease timer.
	renewed := *member.Lock
	renewed.ExpiresAt = now.Add(-time.Hour)
	out = NewClaimStats()
	ObserveClaimStats(&out, renewed, now, map[model.IssueSession]time.Time{renewed.Session(): now.Add(-26 * time.Hour)})
	if out.EndedUnrenewed24h != 1 {
		t.Fatal("lease end lost", out)
	}
	ObserveClaimRunEnd(ends, []model.Issue{member}, run, nil)
	if ObserveClaimStats(&out, *member.Lock, now, ends) {
		t.Fatal("missing completion time claimed a complete count")
	}
}
