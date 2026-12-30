package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestHandoffPusherBoundaries(t *testing.T) {
	t.Run("parked pusher cannot review", func(t *testing.T) {
		s := testStore(t)
		repo := atomicRepository(t, s)
		parkFix(t, s, repo.Canonical, strings.Repeat("a", 40))
		r, _ := accepted(t, s, "subsequent-push")
		v := stepmodel.Review{Repo: r.Repo, SHA: *r.CommitSHA, Reviewer: "parker", RunID: r.ID, Verdict: "ok", Text: "checked"}
		requireCode(t, s.RecordReview(t.Context(), stateport.Action{Actor: v.Reviewer}, v), publicerr.Forbidden)
		v.Reviewer = "reader"
		requireOK(t, s.RecordReview(t.Context(), stateport.Action{Actor: v.Reviewer}, v))
	})
	t.Run("pusher cannot reject then close", func(t *testing.T) {
		s, v := liveFix(t, true)
		a := stateport.Action{Actor: "operator"}
		open, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("still broken"), Verification: "reject"})
		requireOK(t, err)
		if !open.VerifyLive || open.AwaitingVerification != nil || open.State != model.IssueOpen {
			t.Fatal("expected open issue after rejection", open)
		}
		if err = s.CloseIssue(t.Context(), a, stateport.IssueClose{ID: v.ID, Revision: open.Revision}); err == nil {
			t.Fatal("pusher closed rejected fix")
		}
	})
	t.Run("before release", testBeforeRelease)
	t.Run("pending deletion", func(t *testing.T) {
		s, v := liveFix(t, true)
		if err := s.DeleteIssue(t.Context(), stateport.Action{Actor: "operator"}, stateport.IssueClose{ID: v.ID, Revision: v.Revision}); err == nil {
			t.Fatal("pusher deleted pending issue")
		}
	})
	t.Run("another pusher cannot confirm", func(t *testing.T) {
		s, v := liveFix(t, true)
		_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "parker"}, model.IssuePatch{ID: v.ID, Body: new("tested"), Verification: "confirm"})
		requireCode(t, err, publicerr.Forbidden)
	})
}

func testBeforeRelease(t *testing.T) {
	s, v := liveFix(t, false)
	a := stateport.Action{Actor: "operator"}
	if _, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, VerifyLive: new(false)}); err == nil {
		t.Error("pusher disabled verification")
	}
	s, v = liveFix(t, false)
	if err := s.CloseIssue(t.Context(), a, stateport.IssueClose{ID: v.ID, Revision: v.Revision}); err == nil {
		t.Error("pusher closed issue before delivery")
	}
}

func parkFix(t *testing.T, s *Store, repo, sha string) {
	t.Helper()
	who := actor.Actor{Identity: "parker", AuthMethod: "cert"}
	q := model.CIRequest{ReceiveID: "park", Repo: repo, Ref: "refs/heads/parked", ObjectSHA: sha, CommitSHA: &sha, Actor: who, Trigger: model.TriggerBranch}
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: repo, Actor: who, Received: []model.CIRequest{q}})
	requireOK(t, err)
}

func liveFix(t *testing.T, release bool) (*Store, model.Issue) {
	t.Helper()
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	v, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "verify", Upstream: "origin", Repo: repo.Canonical, Branch: "topic", VerifyLive: true})
	requireOK(t, err)
	now = now.Add(time.Second)
	r := deliveryRun(t, s, issueDeliveryRun{"delivery", "fix", stepmodel.RunPassed})
	parkFix(t, s, r.Repo, *r.CommitSHA)
	if release {
		deliverIssueRun(t, s, r)
	}
	v, err = s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if (v.AwaitingVerification != nil) != release {
		t.Fatal("unexpected release state", v)
	}
	return s, v
}
