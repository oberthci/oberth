package store

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBatchLandingAfterClaimEnds(t *testing.T) {
	for _, mode := range []string{"ended", "expired", "own live", "other live", "restricted ended"} {
		t.Run(mode, func(t *testing.T) { checkBatchLandingAfterClaim(t, mode) })
	}
}

func checkBatchLandingAfterClaim(t *testing.T, mode string) {
	t.Helper()
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	who := actor.Actor{Identity: "keeper", AuthMethod: "ssh", Admin: true, Scope: []string{"origin"}}
	action := stateport.Action{Actor: who.Identity, Caller: who}
	issues := createClaimedLandingIssues(t, s, repo.Canonical, action)
	now = now.Add(2 * time.Hour)
	if mode != "expired" {
		for _, v := range issues {
			requireOK(t, s.ChangeIssueLock(t.Context(), action, stateport.IssueLockRequest{ID: v.ID, Owner: who.Identity, Agent: "owner-agent", Release: true}))
		}
	}
	now = now.Add(6 * time.Hour)
	if mode == "own live" || mode == "other live" {
		owner := who.Identity
		if mode == "other live" {
			owner = "another-worker"
		}
		requireOK(t, s.ChangeIssueLock(t.Context(), stateport.Action{Actor: owner}, stateport.IssueLockRequest{ID: issues[0].ID, Owner: owner, Agent: "active-agent"}))
	}
	if mode == "restricted ended" {
		who.Admin, who.Scope = false, []string{"origin", ":push"}
	}
	p := claimLandingPromotion(t, s, who, issues)
	requireOK(t, s.PreparePromotion(t.Context(), action, p))
	requireOK(t, s.FinishPromotion(t.Context(), action, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}))
	seedIssuePublication(t, s, model.Publication{ID: "land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	p, err := s.Promotion(t.Context(), p.ID)
	requireOK(t, err)
	for i, v := range issues {
		want := claimLandingDelivery(i, mode)
		if slices.Contains(p.IssueIDs, v.ID) != (want == "merged") {
			t.Errorf("issue %d attribution = %v; want delivery %s", v.ID, p.IssueIDs, want)
		}
		assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: v.ID, Repo: v.Repo, Ref: v.Branch}, want)
		got, err := s.Issue(t.Context(), v.ID)
		requireOK(t, err)
		if got.State != model.IssueOpen || got.Branch != v.Branch {
			t.Fatal("batch landing changed authored issue state", got)
		}
	}
}

func createClaimedLandingIssues(t *testing.T, s *Store, repo string, action stateport.Action) []model.Issue {
	t.Helper()
	issues := make([]model.Issue, 8)
	for i := range issues {
		v := model.Issue{Kind: model.IssueManual, Title: fmt.Sprintf("landing repair %d", i), Repo: repo, Upstream: "origin"}
		if i < 2 {
			v.Branch = fmt.Sprintf("refs/heads/repair-%d-owner", i)
		}
		var err error
		issues[i], err = s.CreateIssue(t.Context(), action, v)
		requireOK(t, err)
		requireOK(t, s.ChangeIssueLock(t.Context(), action, stateport.IssueLockRequest{ID: issues[i].ID, Owner: action.Actor, Agent: "owner-agent"}))
	}
	return issues
}

func claimLandingPromotion(t *testing.T, s *Store, who actor.Actor, issues []model.Issue) model.Promotion {
	t.Helper()
	run := deliveryRun(t, s, issueDeliveryRun{"landing-run", "landing-source", stepmodel.RunPassed})
	p := model.Promotion{ID: "landing-three", Repo: issues[0].Repo, Actor: who.Identity, Caller: who, SourceRunID: run.ID, SourceRef: "refs/heads/landing-three", SourceSHA: *run.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "landing-result", Commits: map[string]string{}}
	for i, count := range []int{3, 8, 2} {
		for n := range count {
			p.Commits[fmt.Sprintf("%040x", i*10+n+1)] = fmt.Sprintf("fix: repair part %d (#%d)", n, issues[i].ID)
		}
	}
	return p
}

func claimLandingDelivery(i int, mode string) string {
	want := "merged"
	if i >= 3 || mode == "restricted ended" || mode == "other live" && i == 0 {
		want = "none"
	}
	return want
}
