package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueAttributionObservedClaimLifetime(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	a := Action{Actor: "keeper", Caller: actor.Actor{Identity: "keeper", AuthMethod: "ssh", Admin: true}}
	v := model.Issue{State: model.IssueOpen, Repo: "origin/team/repo", Lock: &model.IssueLock{Owner: "another-worker", Agent: "worker", ExpiresAt: now.Add(-time.Hour)}}
	if err := a.CheckIssueAttribution(v, now); err != nil {
		t.Fatal("expired claim blocked attribution", err)
	}
	v.Lock.RunLive = true
	if err := a.CheckIssueAttribution(v, now); err == nil {
		t.Fatal("running work did not protect another owner's expired lease")
	}
	v.Lock.EndedAt = new(now.Add(-time.Minute))
	if err := a.CheckIssueAttribution(v, now); err != nil {
		t.Fatal("ended claim blocked attribution", err)
	}
}
