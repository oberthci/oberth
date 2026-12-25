package store

import (
	"fmt"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
	"time"
)

func TestReviewBatchPublicationControls(t *testing.T) {
	for _, mode := range []string{"failed", "interrupted", "pending publication", "wrong ref", "wrong commit", "unrelated tag", "restart pending"} {
		t.Run(mode, func(t *testing.T) {
			s := testStore(t)
			repo := atomicRepository(t, s)
			now := s.options.Clock()
			s.options.Clock = func() time.Time { return now }
			issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "batch item", Upstream: "origin", Repo: repo.Canonical})
			requireOK(t, err)
			now = now.Add(time.Second)
			run := deliveryRun(t, s, issueDeliveryRun{"batch-source", "source", stepmodel.RunPassed})
			who := claimBatch(issue, "", "lane").Actor
			p := model.Promotion{ID: "p", Repo: repo.Canonical, Actor: who.Identity, Caller: who, SourceRunID: run.ID, SourceSHA: *run.CommitSHA, SourceRef: "refs/heads/landing", TargetRef: "refs/heads/main", ResultSHA: "result", Commits: map[string]string{*run.CommitSHA: fmt.Sprintf("fix: repair (#%d)", issue.ID)}}
			requireOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: p.Actor}, p))
			if mode == "restart pending" {
				fresh, err := Open(t.Context(), s.path, s.options)
				requireOK(t, err)
				defer fresh.Close()
				s = fresh
			}
			status := model.PromotionPassed
			if mode == "failed" {
				status = model.PromotionFailed
			}
			if mode == "interrupted" {
				status = model.PromotionInterrupted
			}
			requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: p.Actor}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: status}))
			pub := model.Publication{ID: "land", Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered}
			switch mode {
			case "pending publication":
				pub.Status = model.PublicationPending
			case "wrong ref":
				pub.Ref = "refs/heads/other"
			case "wrong commit":
				pub.ObjectSHA = "other"
				pub.CommitSHA = new("other")
			}
			seedIssuePublication(t, s, pub)
			want := "none"
			if mode == "unrelated tag" {
				seedIssuePublication(t, s, model.Publication{ID: "tag", Repo: p.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: "unrelated"}})
				want = "merged"
			}
			if mode == "restart pending" {
				want = "merged"
			}
			assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: issue.ID, Repo: p.Repo}, want)
		})
	}
}

func TestReviewLaterRevertDoesNotReleaseBatchIssue(t *testing.T) {
	s := testStore(t)
	repo := atomicRepository(t, s)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "repair", Upstream: "origin", Repo: repo.Canonical})
	requireOK(t, err)
	who := claimBatch(issue, "", "lane").Actor
	fix := strings.Repeat("a", 40)
	previous := ""
	for i := range 2 {
		now = now.Add(time.Second)
		run := deliveryRun(t, s, issueDeliveryRun{fmt.Sprintf("run%d", i), fmt.Sprintf("source%d", i), stepmodel.RunPassed})
		commits := map[string]string{fix: fmt.Sprintf("fix: repair (#%d)", issue.ID)}
		if i == 1 {
			commits = map[string]string{*run.CommitSHA: "Revert repair\n\nThis reverts commit " + fix + "."}
		}
		p := model.Promotion{ID: fmt.Sprintf("p%d", i), Repo: repo.Canonical, Actor: who.Identity, Caller: who, SourceRunID: run.ID, SourceSHA: *run.CommitSHA, SourceRef: fmt.Sprintf("refs/heads/batch%d", i), TargetRef: "refs/heads/main", BaseSHA: previous, ResultSHA: fmt.Sprintf("result%d", i), Commits: commits}
		requireOK(t, s.PreparePromotion(t.Context(), stateport.Action{Actor: p.Actor}, p))
		requireOK(t, s.FinishPromotion(t.Context(), stateport.Action{Actor: p.Actor}, stateport.PromotionUpdate{ID: p.ID, Revision: 1, Status: model.PromotionPassed}))
		seedIssuePublication(t, s, model.Publication{ID: fmt.Sprintf("land%d", i), Repo: p.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
		previous = p.ResultSHA
	}
	seedIssuePublication(t, s, model.Publication{ID: "release", Repo: repo.Canonical, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v1", CommitSHA: previous}})
	assertIssueDelivery(t, s, stateport.IssueBranch{IssueID: issue.ID, Repo: repo.Canonical}, "merged")
}
