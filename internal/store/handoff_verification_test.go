package store

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func liveActor(id string) stateport.Action {
	return stateport.Action{Actor: id, Caller: actor.Actor{Identity: id, AuthMethod: "cert"}}
}

func TestLiveFixCannotRelink(t *testing.T) {
	t.Run("unrelated release", func(t *testing.T) {
		s, released := liveFix(t, true)
		a := liveActor("author")
		v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "verify mine", Upstream: "origin", Repo: released.Repo, Branch: "mine", VerifyLive: true})
		requireOK(t, err)
		receiveLiveRef(t, s, a.Caller, model.CIRequest{Repo: v.Repo, Ref: v.Branch, ObjectSHA: strings.Repeat("c", 40), Trigger: model.TriggerBranch})
		got, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Branch: &released.Branch})
		if err == nil {
			closed, confirmErr := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("tested"), Verification: "confirm"})
			t.Fatalf("relinked to %s, confirmation state %s, error %v", got.Branch, closed.State, confirmErr)
		}
		requireCode(t, err, publicerr.InvalidTransition)
		still, err := s.Issue(t.Context(), v.ID)
		requireOK(t, err)
		if still.Branch != v.Branch || still.AwaitingVerification != nil {
			t.Fatal("refusal changed the link", still)
		}
	})
	t.Run("rejected", func(t *testing.T) {
		s, v := liveFix(t, true)
		a := liveActor("operator")
		_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("broken"), Verification: "reject"})
		requireOK(t, err)
		for _, branch := range []string{"other", "", v.Branch} {
			_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Branch: &branch})
			requireCode(t, err, publicerr.InvalidTransition)
		}
	})
}

func TestLiveFixOptInAuthority(t *testing.T) {
	s := testStore(t)
	a := liveActor("author")
	v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "only mine", Upstream: "origin"})
	requireOK(t, err)
	q := model.IssuePatch{ID: v.ID, VerifyLive: new(true)}
	_, err = s.UpdateIssue(t.Context(), liveActor("unrelated"), q)
	requireCode(t, err, publicerr.Forbidden)
	updated, err := s.UpdateIssue(t.Context(), a, q)
	requireOK(t, err)
	if !updated.VerifyLive {
		t.Fatal("local author could not enable verification")
	}
}

func TestLiveFixAdminDisposition(t *testing.T) {
	for _, stage := range []string{"abandoned", "released", "unknown"} {
		t.Run(stage, func(t *testing.T) {
			s, v := liveFix(t, stage != "abandoned")
			if stage == "unknown" {
				_, err := s.writer.ExecContext(t.Context(), `UPDATE issues SET value=json_remove(value,'$.awaiting_verification.pusher') WHERE id=?`, v.ID)
				requireOK(t, err)
				_, err = s.UpdateIssue(t.Context(), liveActor("verifier"), model.IssuePatch{ID: v.ID, Body: new("checked"), Verification: "confirm"})
				requireCode(t, err, publicerr.Forbidden)
			}
			req := stateport.IssueClose{ID: v.ID, Revision: v.Revision}
			a := liveActor("admin")
			a.Reason = "duplicate"
			if s.CloseIssue(t.Context(), a, req) == nil {
				t.Fatal("reason alone authorized close")
			}
			a.Caller.Admin, a.Caller.Scope = true, []string{"origin"}
			if s.CloseIssue(t.Context(), a, req) == nil {
				t.Fatal("scoped admin closed without verification")
			}
			a.Caller.Scope, a.Reason = nil, "   "
			if s.CloseIssue(t.Context(), a, req) == nil {
				t.Fatal("admin closed without a reason")
			}
			a.Reason = "duplicate"
			requireOK(t, s.CloseIssue(t.Context(), a, req))
			closed, err := s.Issue(t.Context(), v.ID)
			requireOK(t, err)
			if closed.State != model.IssueClosed || closed.ClosedBy != a.Actor || closed.AwaitingVerification != nil || !closed.VerifyLive {
				t.Fatal("wrong administrative closure", closed)
			}
			var reasons int
			err = s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE actor=? AND action='issue.close' AND resource_id=? AND json_extract(details,'$.reason')=?`, a.Actor, formatID(v.ID), a.Reason).Scan(&reasons)
			if err != nil || reasons != 1 {
				t.Fatal("expected one audited override", reasons, err)
			}
		})
	}
}

func receiveLiveRef(t *testing.T, s *Store, who actor.Actor, q model.CIRequest) {
	t.Helper()
	q.Actor, q.ReceiveID = who, who.Identity+"-"+q.Ref
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: who, Received: []model.CIRequest{q}})
	requireOK(t, err)
}

func TestLiveFixTaggerCanConfirm(t *testing.T) {
	for _, other := range []string{"tag only", "branch first", "branch last"} {
		t.Run(other, func(t *testing.T) {
			s, v := liveFix(t, true)
			a := liveActor("tagger")
			sha := v.AwaitingVerification.SHA
			branch := model.CIRequest{Repo: v.Repo, Ref: "refs/heads/another", ObjectSHA: sha, CommitSHA: &sha, Trigger: model.TriggerBranch}
			if other == "branch first" {
				receiveLiveRef(t, s, a.Caller, branch)
			}
			receiveLiveRef(t, s, a.Caller, model.CIRequest{Repo: v.Repo, Ref: "refs/tags/v1.0.0", ObjectSHA: strings.Repeat("b", 40), CommitSHA: &sha, Trigger: model.TriggerTag})
			if other == "branch last" {
				receiveLiveRef(t, s, a.Caller, branch)
			}
			pushed, err := s.PushedCommit(t.Context(), v.Repo, sha, a.Actor)
			if err != nil || !pushed {
				t.Fatal("tag lost review exclusion", err)
			}
			got, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("tested live"), Verification: "confirm"})
			if other != "tag only" {
				requireCode(t, err, publicerr.Forbidden)
			} else if err != nil || got.ClosedBy != a.Actor {
				t.Fatal("tag-only verifier blocked", err)
			}
		})
	}
}
