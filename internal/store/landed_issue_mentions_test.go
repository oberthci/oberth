package store

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestMentionedLandingUpdatesDisplayAndEventsWithoutEndingClaim(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	issue := manualIssue(t, s)
	claim := claimBatch(issue, "claim", "lane")
	acceptClaim(t, s, claim, fmt.Sprintf("#%d claimed for 60m", issue.ID))
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"batch-source", strings.Repeat("a", 40), stepmodel.RunPassed})
	sha := strings.Repeat("b", 40)
	p := model.Promotion{ID: "mention", Repo: repo.Canonical, TargetRef: "refs/heads/main", SourceRef: "refs/heads/batch",
		SourceRunID: run.ID, SourceSHA: *run.CommitSHA, ResultSHA: sha, MentionedIssueIDs: []int64{issue.ID},
		Actor: "integrator", Caller: actor.Actor{Identity: "integrator"}}
	pub := model.Publication{ID: "mention-pub", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: sha, CommitSHA: &sha, Actor: p.Actor, PreviousSHA: new("")}
	a := stateport.Action{Actor: p.Actor}
	branch := stateport.IssueBranch{Repo: p.Repo, IssueID: issue.ID}
	prepareMentionedLanding(t, s, p, pub)
	assertIssueDelivery(t, s, branch, "none")
	if count := mergedIssueEvents(t, s, pub, issue.ID); count != 0 {
		t.Fatalf("before delivery: %d issue events", count)
	}
	requireOK(t, s.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: pub.ID, Delivered: true, Attempt: 1}))
	assertIssueDelivery(t, s, branch, "merged")
	if count := mergedIssueEvents(t, s, pub, issue.ID); count != 1 {
		t.Fatalf("after delivery: %d issue events", count)
	}
	got, err := s.ScopedIssue(t.Context(), stateport.IssueScope{}, issue.ID)
	requireOK(t, err)
	if got.Lock == nil || !got.Lock.Live(now) || got.Lock.Owner != claim.Actor.Identity {
		t.Fatalf("partial landing ended another worker's claim: %+v", got.Lock)
	}
}

func TestMentionedLandingReleaseStaysMerged(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	issue := manualIssue(t, s)
	now = now.Add(time.Second)
	p := batchRevertPromotion(t, s, model.Promotion{ID: "uncertain-landing", Repo: repo.Canonical,
		TargetRef: "refs/heads/main", MentionedIssueIDs: []int64{issue.ID}})
	if !p.BatchUncertain || len(p.IssueIDs) != 0 {
		t.Fatalf("fixture produced strict evidence: %+v", p)
	}
	batchRevertRelease(t, s, p, "v1")
	assertIssueDelivery(t, s, stateport.IssueBranch{Repo: p.Repo, IssueID: issue.ID}, "merged")
}

func prepareMentionedLanding(t *testing.T, s *Store, p model.Promotion, pub model.Publication) {
	t.Helper()
	a := stateport.Action{Actor: p.Actor}
	ctx := t.Context()
	requireOK(t, s.PreparePromotion(ctx, a, p))
	requireOK(t, s.FinishPromotion(ctx, a, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}))
	requireOK(t, s.PreparePublication(ctx, a, stateport.PublicationIntent{Publication: pub}))
	_, err := s.StartPublicationAttempt(ctx, a, stateport.PublicationAttempt{ID: pub.ID})
	requireOK(t, err)
}

func mergedIssueEvents(t *testing.T, s *Store, pub model.Publication, id int64) int {
	t.Helper()
	page, err := s.Events(t.Context(), stateport.EventFilter{Repositories: []string{pub.Repo}, Limit: 30})
	requireOK(t, err)
	count := 0
	for _, e := range page.Events {
		if e.PromotionID == pub.PromotionID && e.Kind == string(model.EventIssueUpdated) && e.Repo == pub.Repo && e.IssueID == id {
			count++
		}
	}
	return count
}

func TestMentionedPromotionBoundsMatchedIssues(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	foreign, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "Different repository", Repo: "origin/team/other", Upstream: "origin"})
	requireOK(t, err)
	ids := []int64{foreign.ID}
	for range 257 {
		ids = append(ids, manualIssue(t, s).ID)
	}
	p := model.Promotion{ID: "many", Repo: repo.Canonical, Actor: "integrator", Caller: actor.Actor{Identity: "integrator"},
		ResultSHA: "result", MentionedIssueIDs: ids}
	requireOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: p.Actor}, p))
	got, err := s.Promotion(t.Context(), p.ID)
	requireOK(t, err)
	if !slices.Equal(got.MentionedIssueIDs, ids[1:257]) || !got.MoreMentionedIssues || len(got.IssueIDs) != 0 {
		t.Fatalf("stored mentions = %v, more = %t, strict = %v", got.MentionedIssueIDs, got.MoreMentionedIssues, got.IssueIDs)
	}
}

func TestRunIssueMentionsFollowActiveRunAndRerun(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	issue := manualIssue(t, s)
	other, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "Different repository", Repo: "origin/team/other", Upstream: "origin"})
	requireOK(t, err)
	sha := strings.Repeat("a", 40)
	q := model.CIRequest{ReceiveID: "batch-work", Repo: repo.Canonical, Ref: "refs/heads/batch", ObjectSHA: sha, CommitSHA: &sha,
		Actor: actor.Actor{Identity: "worker", AuthMethod: "cert"}, Trigger: model.TriggerBranch, CommitIssueIDs: []int64{issue.ID, other.ID}}
	input := stateport.Acceptance{Request: q, Prepared: serviceAdmission(t, q.ReceiveID, q)}
	run, err := acceptForTest(t.Context(), s, input)
	requireOK(t, err)
	fixture := runMentionFixture{s, issue.ID}
	fixture.check(t, run, true)
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	visible, err := s.ScopedIssue(t.Context(), scope, other.ID)
	requireOK(t, err)
	if visible.RunLive || visible.RunID != "" {
		t.Fatalf("cross-repository run tied to issue: %+v", visible)
	}
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: q.Actor.Identity}, stateport.RunUpdate{ID: run.ID, Revision: run.Revision, Status: stepmodel.RunFailed}))
	fixture.check(t, run, false)
	input.Request.CommitIssueIDs = nil
	rerun := reacceptance(t, input, "batch-rerun")
	rerun.RerunOf = run.ID
	next, err := acceptForTest(t.Context(), s, rerun)
	requireOK(t, err)
	fixture.check(t, next, true)
}

type runMentionFixture struct {
	*Store
	issueID int64
}

func (s runMentionFixture) check(t *testing.T, run stateport.Run, active bool) {
	id := s.issueID
	t.Helper()
	ctx := t.Context()
	scope := stateport.IssueScope{Upstreams: []string{"origin"}}
	v, err := s.ScopedIssue(ctx, scope, id)
	requireOK(t, err)
	if v.RunLive != active || (v.RunID == run.ID) != active {
		t.Fatalf("active run = %q, live = %t, want %t", v.RunID, v.RunLive, active)
	}
	branch := stateport.IssueBranch{Repo: run.Repo, Ref: run.Ref}
	links, _, err := s.RunIssuesForRun(ctx, scope, branch, run.ID)
	requireOK(t, err)
	if len(links) != 1 || links[0].ID != id {
		t.Fatalf("run issue links = %+v", links)
	}
	links, _, err = s.RunIssuesForRun(ctx, stateport.IssueScope{Upstreams: []string{"private"}}, branch, run.ID)
	requireOK(t, err)
	if len(links) != 0 {
		t.Fatalf("hidden issue links = %+v", links)
	}
}
