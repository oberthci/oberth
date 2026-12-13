package store

import (
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"testing"
	"time"
)

func TestPushParkedClaimAppendRenewalAndExpiry(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	b := claimBatch(v, "parked-base", "lane")
	b.Actor.Scope = []string{":push", v.Repo}
	b.Received[0].Actor = b.Actor
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	var runs int
	requireOK(t, s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM runs`).Scan(&runs))
	if runs != 0 {
		t.Fatal("parked claim started CI")
	}
	now = now.Add(20 * time.Minute)
	a := stateport.Action{Actor: b.Actor.Identity, Caller: b.Actor, IssueSession: model.IssueSession{Agent: "other-label", Host: "other-host"}}
	_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("progress")})
	requireOK(t, err)
	got, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if got.Lock == nil || got.Lock.ExpiresAt != now.Add(time.Hour) {
		t.Fatal("owner label changed renewal", got.Lock)
	}
	now = now.Add(time.Hour)
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("expired write")})
	requireCode(t, err, publicerr.Forbidden)
	got, err = s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if got.Body != "progress" {
		t.Fatal("expired claim wrote", got)
	}
}

func TestPushClaimLiveRunOutlastsLease(t *testing.T) {
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	b := claimBatch(v, "live-base", "lane")
	b.Actor.Scope = []string{":push", v.Repo}
	b.Received[0].Actor = b.Actor
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	r, _ := accepted(t, s, "lane-live")
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,origin=json_set(origin,'$.actor',?,'$.trigger','branch') WHERE id=?`, b.Received[0].Ref, b.Actor.Identity, r.ID)
	requireOK(t, err)
	now = now.Add(2 * time.Hour)
	a := stateport.Action{Actor: b.Actor.Identity, Caller: b.Actor}
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{v.Repo}}, v.ID)
	requireOK(t, err)
	requireOK(t, a.CheckIssueClaim(got, now))
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("live progress")})
	requireOK(t, err)
	_, err = s.writer.ExecContext(t.Context(), `UPDATE runs SET status='passed' WHERE id=?`, r.ID)
	requireOK(t, err)
	now = now.Add(time.Hour)
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("late progress")})
	requireCode(t, err, publicerr.Forbidden)
}
