package store

import (
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
	"time"
)

func TestReviewDirectReleaseStillCloses(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	repo := atomicRepository(t, s)
	issue, err := s.CreateIssue(t.Context(), stateport.Action{Actor: "operator"}, model.Issue{Kind: model.IssueManual, Title: "direct delivery", Upstream: "origin", Repo: repo.Canonical, Branch: "topic"})
	requireOK(t, err)
	now = now.Add(time.Second)
	run := deliveryRun(t, s, issueDeliveryRun{"review-direct", "sha", stepmodel.RunPassed})
	deliverIssueRun(t, s, run)
	got, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if got.State != model.IssueClosed {
		t.Fatalf("directly linked released issue state=%s, want closed", got.State)
	}
}
