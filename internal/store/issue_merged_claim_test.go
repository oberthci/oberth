package store

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestLandedUnrelatedBranchPreservesClaim(t *testing.T) {
	for _, branch := range []string{"refs/heads/topic", "refs/heads/fix/999999-other"} {
		t.Run(branch, func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			_, err := s.UpdateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.IssuePatch{ID: v.ID, Branch: &branch})
			requireOK(t, err)
			requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: "worker"}, stateport.IssueLockRequest{ID: v.ID, Owner: "worker"}))
			before, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
			requireOK(t, err)
			now = now.Add(time.Second)
			promotion, publication := prepareClaimLanding(t, s, v.Repo, branch)
			requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion))
			requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, publication))
			head := independentHead(t, s.readers)
			after, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
			requireOK(t, err)
			// Delivery may change independently; authored facts and claim evidence may not.
			before.Lock.SecondsLeft = after.Lock.SecondsLeft
			if before.RunLive || !after.RunLive {
				t.Fatal("newly accepted source run must become visible")
			}
			before.RunLive, before.RunAgent = after.RunLive, after.RunAgent
			if !reflect.DeepEqual(before, after) || !after.Lock.Live(now) {
				t.Fatal("landing unrelated to a named fix claim changed the issue", before, after)
			}
			page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{View: "in-progress", Limit: 20})
			requireOK(t, err)
			if page.Total != 1 || page.Counts.Views[model.IssueViewInProgress] != 1 || len(page.LeaseAgents) != 1 || independentHead(t, s.readers) != head {
				t.Fatal("landing changed working claims or observation wrote", page)
			}
		})
	}
}

func TestNamedFixMergeEndsExplicitRunClaim(t *testing.T) {
	for _, slug := range []bool{false, true} {
		t.Run(fmt.Sprintf("slug=%v", slug), func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			branch := fmt.Sprintf("refs/heads/fix/%d", v.ID)
			if slug {
				branch += "-work"
			}
			a := stateport.Action{Actor: "promoter"}
			_, err := s.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Branch: &branch})
			requireOK(t, err)
			requireOK(t, s.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: v.ID, Owner: a.Actor}))
			now = now.Add(time.Second)
			promotion, publication := prepareClaimLanding(t, s, v.Repo, branch)
			source, err := s.Run(t.Context(), "landing-source")
			requireOK(t, err)
			requireOK(t, s.Finish(t.Context(), a, stateport.RunUpdate{ID: source.ID, Revision: source.Revision, Status: stepmodel.RunPassed}))
			q := model.CIRequest{ReceiveID: "live-after-source", Repo: v.Repo, Ref: branch, ObjectSHA: source.ObjectSHA, CommitSHA: source.CommitSHA, Actor: actor.Actor{Identity: a.Actor, AuthMethod: "cert"}, Trigger: model.TriggerBranch}
			live, err := acceptForTest(t.Context(), s, stateport.Acceptance{Request: q, Prepared: serviceAdmission(t, "live-after-source", q)})
			requireOK(t, err)
			now = now.Add(48 * time.Hour)
			got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
			requireOK(t, err)
			if got.Lock == nil || !got.Lock.Live(now) || !got.Lock.RunLive || got.Lock.RunID != live.ID {
				t.Fatal("queued branch run did not keep the expired explicit claim", got)
			}
			requireOK(t, s.FinishPromotion(t.Context(), a, promotion))
			got, err = s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
			requireOK(t, err)
			if got.Lock == nil || !got.Lock.Live(now) {
				t.Fatal("promotion without landing receipt ended the claim", got)
			}
			requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, publication))
			assertNamedClaimMergeEnd(t, s, v, branch)
		})
	}
}

func assertNamedClaimMergeEnd(t *testing.T, s *Store, v model.Issue, branch string) {
	t.Helper()
	now := s.options.Clock()
	head := independentHead(t, s.readers)
	assertIssueDelivery(t, s, stateport.IssueBranch{Repo: v.Repo, Ref: branch, IssueID: v.ID}, "merged")
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
	requireOK(t, err)
	if got.Lock == nil || got.Lock.Live(now) || got.Lock.RunLive || got.Lock.EndedAt == nil {
		t.Fatal("complete named-ID merge did not end the run-backed claim", got)
	}
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{View: "in-progress", Limit: 20})
	requireOK(t, err)
	if page.Total != 1 || len(page.LeaseAgents) != 0 || independentHead(t, s.readers) != head {
		t.Fatal("merged claim still counted or observation wrote", page)
	}
}

func TestPushClaimMergeRequiresCompleteScopedEvidence(t *testing.T) {
	for _, receiptFirst := range []bool{false, true} {
		for _, foreign := range []bool{false, true} {
			t.Run(fmt.Sprintf("receipt-first=%v/foreign=%v", receiptFirst, foreign), func(t *testing.T) {
				checkClaimLandingEvidence(t, receiptFirst, foreign)
			})
		}
	}
}

func checkClaimLandingEvidence(t *testing.T, receiptFirst, foreign bool) {
	t.Helper()
	s := testStore(t)
	atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	v := manualIssue(t, s)
	b := claimBatch(v, "claim", "lane")
	acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
	repo := v.Repo
	if foreign {
		repo = "origin/team/other"
		_, err := s.RegisterRepository(t.Context(), stateport.Action{Actor: "operator"}, repo)
		requireOK(t, err)
	}
	now = now.Add(time.Second)
	promotion, publication := prepareClaimLanding(t, s, repo, b.Received[0].Ref)
	finish := func() { requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion)) }
	settle := func() {
		requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, publication))
	}
	first, second := finish, settle
	if receiptFirst {
		first, second = settle, finish
	}
	first()
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
	requireOK(t, err)
	if got.Lock == nil || !got.Lock.Live(now) {
		t.Fatal("incomplete landing evidence ended claim", got)
	}
	second()
	if delivery := readBranchDelivery(t, s, repo, b.Received[0].Ref); delivery != "merged" {
		t.Fatal("complete evidence did not prove a landing", delivery)
	}
	head := independentHead(t, s.readers)
	got, err = s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
	requireOK(t, err)
	if got.Lock == nil || got.Lock.Live(now) != foreign {
		t.Fatal("complete landing evidence used the wrong repository", got)
	}
	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{}, model.IssueFilter{View: "in-progress", Limit: 20})
	requireOK(t, err)
	if page.Total != 1 || (len(page.LeaseAgents) == 1) != foreign || independentHead(t, s.readers) != head {
		t.Fatal("working selection differs or observation wrote", page)
	}
	b.ReceiveID, b.Received[0].ReceiveID = "after-landing", "after-landing"
	want := "branch merged"
	if foreign {
		want = "claimed for 60m"
	}
	acceptClaim(t, s, b, publicerr.IssueClaimLine(v.ID, want))
}

func prepareClaimLanding(t *testing.T, s *Store, repo, ref string) (stateport.PromotionUpdate, stateport.PublicationResult) {
	t.Helper()
	return prepareClaimLandingNamed(t, s, claimLandingInput{repo, ref, "landing", strings.Repeat("a", 40)})
}

type claimLandingInput struct{ repo, ref, id, sha string }

func prepareClaimLandingNamed(t *testing.T, s *Store, in claimLandingInput) (stateport.PromotionUpdate, stateport.PublicationResult) {
	t.Helper()
	repo, ref, id, sha := in.repo, in.ref, in.id, in.sha
	q := model.CIRequest{ReceiveID: id + "-source", Repo: repo, Ref: ref, ObjectSHA: sha, CommitSHA: &sha, Actor: actor.Actor{Identity: "promoter", AuthMethod: "cert"}, Trigger: model.TriggerBranch}
	r, err := acceptForTest(t.Context(), s, stateport.Acceptance{Request: q, Prepared: serviceAdmission(t, id+"-source", q)})
	requireOK(t, err)
	p := model.Promotion{ID: id, Repo: repo, SourceRunID: r.ID, SourceSHA: *r.CommitSHA, SourceRef: ref, TargetRef: "refs/heads/main", ResultSHA: strings.Repeat("b", 40), Actor: "promoter", Caller: actor.Actor{Identity: "promoter"}}
	requireOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: p.Actor}, p))
	pub := model.Publication{ID: id + "-pub", Repo: repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Actor: "publisher", PreviousSHA: new("")}
	requireOK(t, s.PreparePublication(t.Context(), stateport.Action{Actor: pub.Actor}, stateport.PublicationIntent{Publication: pub}))
	_, err = s.StartPublicationAttempt(t.Context(), stateport.Action{Actor: pub.Actor}, stateport.PublicationAttempt{ID: pub.ID})
	requireOK(t, err)
	return stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}, stateport.PublicationResult{ID: pub.ID, Attempt: 1, Delivered: true}
}

func TestPushClaimReleaseEvidenceArrivalOrders(t *testing.T) {
	for _, receiptFirst := range []bool{false, true} {
		t.Run(fmt.Sprint(receiptFirst), func(t *testing.T) {
			s := testStore(t)
			atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			v := manualIssue(t, s)
			b := claimBatch(v, "claim", "lane")
			acceptClaim(t, s, b, fmt.Sprintf("#%d claimed for 60m", v.ID))
			now = now.Add(time.Second)
			promotion, landing := prepareClaimLanding(t, s, v.Repo, b.Received[0].Ref)
			release := prepareClaimRelease(t, s, v.Repo)
			requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, landing))
			finish := func() { requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: "promoter"}, promotion)) }
			settle := func() { requireOK(t, s.SettlePublication(t.Context(), stateport.Action{Actor: "publisher"}, release)) }
			first, second := finish, settle
			if receiptFirst {
				first, second = settle, finish
			}
			first()
			got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
			requireOK(t, err)
			if got.State != model.IssueOpen || got.Lock == nil || got.Lock.Live(now) != receiptFirst {
				t.Fatal("claim did not follow complete merge evidence before release", got)
			}
			second()
			got, err = s.ScopedIssue(t.Context(), stateport.IssueScope{}, v.ID)
			requireOK(t, err)
			if got.State != model.IssueClosed || got.Lock != nil || got.LastWorker == nil || got.LastWorker.EndedAt == nil {
				t.Fatal("complete release did not close issue and release claim", got)
			}
		})
	}
}

func prepareClaimRelease(t *testing.T, s *Store, repo string) stateport.PublicationResult {
	t.Helper()
	sha := strings.Repeat("b", 40)
	q := model.CIRequest{ReceiveID: "release-source", Repo: repo, Ref: "refs/tags/v1.0.0", ObjectSHA: sha, CommitSHA: &sha, Actor: actor.Actor{Identity: "publisher", AuthMethod: "cert"}, Trigger: model.TriggerTag}
	r, err := acceptForTest(t.Context(), s, stateport.Acceptance{Request: q, Release: true, Prepared: serviceAdmission(t, "release-source", q)})
	requireOK(t, err)
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "publisher"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}))
	pub := model.Publication{ID: "release-pub", Repo: repo, RunID: r.ID, Ref: q.Ref, ObjectSHA: sha, CommitSHA: &sha, Actor: "publisher", PreviousSHA: new("")}
	requireOK(t, s.PreparePublication(t.Context(), stateport.Action{Actor: pub.Actor}, stateport.PublicationIntent{Publication: pub}))
	_, err = s.StartPublicationAttempt(t.Context(), stateport.Action{Actor: pub.Actor}, stateport.PublicationAttempt{ID: pub.ID})
	requireOK(t, err)
	return stateport.PublicationResult{ID: pub.ID, Attempt: 1, Delivered: true, Release: &model.ReleaseReceipt{PublicationID: pub.ID, RunID: r.ID, Tag: q.Ref, CommitSHA: sha}}
}
