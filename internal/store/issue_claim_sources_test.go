package store

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func TestParkedPushClaimStatsSurviveRenewal(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	v := manualIssue(t, s)
	b := claimBatch(v, "parked-base", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	q := stateport.IssueLockRequest{ID: v.ID, Owner: b.Actor.Identity, Agent: b.ClaimAgent}
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: q.Owner}, q))
	got, err := s.AssistStats(t.Context(), stateport.AssistStatsFilter{Since: now.Add(-time.Hour), Until: now, Repositories: []string{v.Repo}})
	requireOK(t, err)
	if got.Claims == nil || got.Claims.LiveBySource["push"] != 1 {
		t.Fatalf("want one parked push claim, got %+v", got.Claims)
	}
}

func TestExplicitClaimAfterPushExpiryStartsANewLease(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	b := claimBatch(v, "first", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	now = now.Add(model.IssueLeaseDuration)
	q := stateport.IssueLockRequest{ID: v.ID, Owner: b.Actor.Identity, Agent: b.ClaimAgent}
	requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: q.Owner}, q))
	got, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if got.Lock == nil || got.Lock.FromPush || !got.Lock.AcquiredAt.Equal(now) {
		t.Fatal("expired push carried forward", got.Lock)
	}
}

func TestNewClaimDoesNotRenewExpiredSibling(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	first, second := manualIssue(t, s), manualIssue(t, s)
	a := stateport.Action{Actor: "holder"}
	acquire := func(id int64) {
		requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: id, Owner: a.Actor}))
	}
	acquire(first.ID)
	now = now.Add(model.IssueLeaseDuration)
	old, err := s.Issue(t.Context(), first.ID)
	requireOK(t, err)
	if old.Lock.Live(now) {
		t.Fatal("precondition")
	}
	acquire(second.ID)
	got, err := s.Issue(t.Context(), first.ID)
	requireOK(t, err)
	if got.Lock.Live(now) {
		t.Errorf("claim expired %v ago, now live for %v", now.Sub(old.Lock.ExpiresAt), got.Lock.ExpiresAt.Sub(now))
	}
}

func TestIssueBodyPrecondition(t *testing.T) {
	s := testStore(t)
	v := manualIssue(t, s)
	replacement := v.Body + "changed"
	p := model.IssuePatch{ID: v.ID, ExpectedRevision: &v.Revision, ExpectedBodySHA256: strings.Repeat("0", 64), Body: &replacement}
	_, updateErr := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, p)
	after, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	requireCode(t, updateErr, publicerr.Conflict)
	if after.Body != v.Body || v.Revision != after.Revision {
		t.Errorf("mismatched body precondition: update error=%v, body changed=%t, revision %d to %d", updateErr, after.Body != v.Body, v.Revision, after.Revision)
	}

	p.ExpectedBodySHA256 = fmt.Sprintf("%X", sha256.Sum256([]byte(v.Body)))
	saved, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, p)
	requireOK(t, err)
	if saved.Body != replacement || saved.Revision != v.Revision+1 {
		t.Fatal("matching body guard did not apply once")
	}
	p.ExpectedRevision = nil
	_, err = s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, p)
	requireCode(t, err, publicerr.Conflict)
}
