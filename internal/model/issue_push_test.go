package model

import (
	"math"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestFixBranchIssueGrammar(t *testing.T) {
	for _, tc := range []struct {
		ref  string
		want []int64
	}{
		{"refs/heads/fix/12-work", []int64{12}}, {"refs/heads/fix/12-13-work", []int64{12, 13}},
		{"refs/heads/fix/12-12-work", []int64{12}}, {"refs/heads/fix/12-slug-13", []int64{12}},
		{"refs/tags/fix/12-work", nil}, {"refs/heads/topic", nil}, {"refs/heads/fix/12", nil},
		{"refs/heads/fix/12-13", nil}, {"refs/heads/fix/12-", nil}, {"refs/heads/fix/0-work", nil},
		{"refs/heads/fix/01-work", nil}, {"refs/heads/fix/+12-work", nil}, {"refs/heads/fix/9223372036854775808-work", nil},
	} {
		got, claimable := FixBranchIssues(tc.ref)
		if !claimable {
			got = nil
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: %v want %v", tc.ref, got, tc.want)
		}
	}
}

func TestClaimNextBoundsAndLiveRun(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	v := Issue{ID: math.MaxInt64, State: IssueOpen, Lock: &IssueLock{Owner: "holder", ExpiresAt: now.Add(15 * time.Minute)}}
	if next := ClaimNext(v, "holder", now); next == nil || len(next.Message) > 40 || !strings.Contains(next.Message, "push") {
		t.Fatal(next)
	}
	if next := ClaimNext(v, "other", now); next != nil {
		t.Fatal(next)
	}
	v.Lock.RunLive = true
	if next := ClaimNext(v, "holder", now); next != nil {
		t.Fatal("live run advertised expiry", next)
	}
}

func TestIssueLeaseExistingNumericBranchLiveness(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	issue := Issue{ID: 12, Repo: "origin/team/repo", Lock: &IssueLock{Owner: "holder", AcquiredAt: at}}
	for _, ref := range []string{"refs/heads/fix/12", "refs/heads/fix/012", "refs/heads/fix/+12", "refs/heads/fix/12-"} {
		run := IssueLeaseRun{Repo: issue.Repo, Ref: ref, Actor: "holder", Trigger: "branch", State: "queued", CreatedAt: at}
		if !run.Keeps(issue) {
			t.Fatal("existing run evidence lost mapping", ref)
		}
		_, claimable := FixBranchIssues(ref)
		if claimable {
			t.Fatal("non-claim branch became claimable", ref)
		}
	}
}
