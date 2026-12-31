package store

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func liveActor(id string) stateport.Action {
	return stateport.Action{Actor: id, Caller: actor.Actor{Identity: id, AuthMethod: "cert"}}
}

func TestLiveFixRequiresObservation(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	sha := strings.Repeat("a", 40)
	parkFix(t, s, repo.Canonical, sha)
	a := liveActor("independent")
	v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "verify", Upstream: "origin", Repo: repo.Canonical, VerifyLive: true})
	requireOK(t, err)
	branch := "refs/heads/parked"
	q := model.IssuePatch{ID: v.ID, Branch: &branch}
	_, err = s.UpdateIssue(t.Context(), a, q)
	requireCode(t, err, publicerr.InvalidTransition)
	a.IssueHead = &stateport.ReceivedRef{Repo: v.Repo, Ref: branch, ObjectSHA: sha}
	linked, err := s.UpdateIssue(t.Context(), a, q)
	requireOK(t, err)
	if linked.Branch != branch || linked.AwaitingVerification != nil {
		t.Fatal("expected an unreleased link after observing the parked head", linked)
	}
}

func TestLiveFixRejectsStaleFirstLink(t *testing.T) {
	s, released := liveFix(t, true)
	later := s.options.Clock().Add(time.Hour)
	s.options.Clock = func() time.Time { return later }
	a := liveActor("independent")
	v, err := s.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "verify mine", Upstream: "origin", VerifyLive: true})
	requireOK(t, err)
	a.IssueHead = &stateport.ReceivedRef{Repo: released.Repo, Ref: released.Branch, ObjectSHA: released.AwaitingVerification.SHA}
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Repo: &released.Repo, Branch: &released.Branch})
	if err == nil {
		got, confirmErr := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("tested"), Verification: "confirm"})
		t.Fatalf("accepted old release, confirmation state %s, error %v", got.State, confirmErr)
	}
	requireCode(t, err, publicerr.InvalidTransition)
	still, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if still.Revision != v.Revision || still.Repo != "" || still.Branch != "" || still.AwaitingVerification != nil {
		t.Fatal("stale link persisted", still)
	}
}

func TestLiveFixCannotClearWhileClosed(t *testing.T) {
	s, v := liveFix(t, false)
	admin := liveActor("admin")
	admin.Caller.Admin, admin.Reason = true, "abandoned"
	requireOK(t, s.CloseIssue(t.Context(), admin, stateport.IssueClose{ID: v.ID, Revision: v.Revision}))
	for _, a := range []stateport.Action{liveActor("other"), admin} {
		_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, VerifyLive: new(false)})
		requireCode(t, err, publicerr.InvalidTransition)
	}
	requireOK(t, s.ReopenIssue(t.Context(), admin, stateport.IssueClose{ID: v.ID, Revision: v.Revision + 1}))
	err := s.CloseIssue(t.Context(), liveActor("other"), stateport.IssueClose{ID: v.ID, Revision: v.Revision + 2})
	requireCode(t, err, publicerr.InvalidTransition)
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

func TestLiveFixClaimCannotRelink(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	v, err := s.CreateIssue(t.Context(), liveActor("creator"), model.Issue{Kind: model.IssueManual, Title: "live", Upstream: "origin", Repo: repo.Canonical, VerifyLive: true})
	requireOK(t, err)
	first := claimBatch(v, "first", "lane")
	_, err = s.AcceptBatch(t.Context(), first)
	requireOK(t, err)
	deleteRelinkBranch(t, s, first, "deleted")
	second := claimBatch(v, "second", "lane")
	second.Received[0].Ref += "-other"
	acceptClaim(t, s, second, publicerr.IssueClaimLine(v.ID, "branch differs"))
	got, err := s.Issue(t.Context(), v.ID)
	requireOK(t, err)
	if got.Branch != first.Received[0].Ref {
		t.Fatal("automatic claim replaced the verified link", got.Branch)
	}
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

func TestLiveFixConfirmationIsNotWaived(t *testing.T) {
	s, v := liveFix(t, true)
	a := liveActor("independent")
	_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("tested"), Verification: "confirm"})
	requireOK(t, err)
	var records int
	err = s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE actor=? AND action='issue.close' AND resource_id=? AND json_extract(details,'$.verification') IS NOT 'waived'`, a.Actor, formatID(v.ID)).Scan(&records)
	if err != nil || records != 1 {
		t.Fatal("confirmation must remain distinct from waiver", records, err)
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
			checkAdministrativeClose(t, s, v)
		})
	}
}

func checkAdministrativeClose(t *testing.T, s *Store, v model.Issue) {
	t.Helper()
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
	closed, err := s.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, v.ID)
	requireOK(t, err)
	if closed.State != model.IssueClosed || closed.ClosedBy != a.Actor || closed.AwaitingVerification != nil || !closed.VerifyLive {
		t.Fatal("wrong administrative closure", closed)
	}
	var reasons int
	err = s.readers.QueryRowContext(t.Context(), `SELECT count(*) FROM audit WHERE actor=? AND action='issue.close' AND resource_id=? AND json_extract(details,'$.reason')=? AND json_extract(details,'$.verification')='waived'`, a.Actor, formatID(v.ID), a.Reason).Scan(&reasons)
	if err != nil || reasons != 1 {
		t.Fatal("expected one audited override", reasons, err)
	}
}

func receiveLiveRef(t *testing.T, s *Store, who actor.Actor, q model.CIRequest) {
	t.Helper()
	q.Actor, q.ReceiveID = who, who.Identity+"-"+q.Ref
	_, err := s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: who, Received: []model.CIRequest{q}})
	requireOK(t, err)
}

func TestLiveFixTagRunDoesNotDisqualify(t *testing.T) {
	s, v := liveFix(t, true)
	r, _ := accepted(t, s, "tag-run")
	r.Ref, r.CommitSHA = "refs/tags/v1.0.0", &v.AwaitingVerification.SHA
	r.Origin.Actor, r.Origin.Trigger = "tagger", model.TriggerTag
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,summary=?,origin=? WHERE id=?`, r.Ref, encode(r.RunSummary), encode(r.Origin), r.ID)
	requireOK(t, err)
	a := liveActor("tagger")
	pushed, err := s.PushedCommit(t.Context(), v.Repo, *r.CommitSHA, a.Actor)
	if err != nil || !pushed {
		t.Fatal("unrecorded tag actor", err)
	}
	_, err = s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new("tested live"), Verification: "confirm"})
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
