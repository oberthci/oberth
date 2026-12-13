package store

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

type issueDeliveryRun struct {
	id, sha string
	status  stepmodel.RunStatus
}

func deliveryRun(t *testing.T, s *Store, input issueDeliveryRun) stateport.Run {
	t.Helper()
	id, sha, status := input.id, input.sha, input.status
	digest := sha256.Sum256([]byte(sha))
	sha = hex.EncodeToString(digest[:20])
	r, admission := accepted(t, s, id)
	r.CommitSHA, r.ObjectSHA, r.Ref = new(sha), sha, "refs/heads/topic"
	_, err := s.writer.ExecContext(t.Context(), `UPDATE runs SET ref=?,summary=? WHERE id=?`, r.Ref, encode(r.RunSummary), r.ID)
	requireOK(t, err)
	q := admission.Request.Clone()
	q.ReceiveID, q.Ref, q.ObjectSHA, q.CommitSHA = "head-"+id, r.Ref, sha, &sha
	_, err = s.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}})
	requireOK(t, err)
	requireOK(t, s.Finish(t.Context(), stateport.Action{Actor: "observer"}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: status}))
	return r
}

func deliverIssueRun(t *testing.T, s *Store, r stateport.Run) {
	t.Helper()
	p := model.Promotion{ID: "p-" + r.ID, Repo: r.Repo, SourceRunID: r.ID, SourceRef: r.Ref, SourceSHA: *r.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "result-" + r.ID, Status: model.PromotionPassed}
	seedIssuePromotion(t, s, p)
	seedIssuePublication(t, s, model.Publication{ID: "pub-" + r.ID, Repo: r.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered})
	seedIssuePublication(t, s, model.Publication{ID: "release-" + r.ID, Repo: r.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "v-" + r.ID, CommitSHA: p.ResultSHA}})
}

func assertIssueDelivery(t *testing.T, s *Store, b stateport.IssueBranch, want string) {
	t.Helper()
	got, err := readDeliveryEvidence(t, s, []stateport.IssueBranch{b})
	requireOK(t, err)
	if got[b] != want {
		t.Fatalf("delivery = %q; want %q", got[b], want)
	}

	page, err := s.ScopedIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, model.IssueFilter{Repo: b.Repo, State: "all", Limit: 200})
	requireOK(t, err)
	for _, v := range page.Issues {
		if v.ID == b.IssueID && v.Delivery != want {
			t.Fatalf("snapshot delivery = %q; want %q", v.Delivery, want)
		}
	}
}

func TestIssueDeliveryManualCreationAndReopenFloors(t *testing.T) {
	s := testStore(t)
	now := s.options.Clock()
	s.options.Clock = func() time.Time { return now }
	old := deliveryRun(t, s, issueDeliveryRun{"before-issue", "old", stepmodel.RunPassed})
	now = now.Add(time.Hour)
	action := stateport.Action{Actor: "operator"}
	issue, err := s.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "repair", Upstream: "origin", Repo: old.Repo, Branch: old.Ref})
	requireOK(t, err)
	b := stateport.IssueBranch{Repo: old.Repo, Ref: old.Ref, IssueID: issue.ID}
	deliverIssueRun(t, s, old) // Publication after creation does not make old code new.
	assertIssueDelivery(t, s, b, "none")
	now = now.Add(time.Hour)
	fresh := deliveryRun(t, s, issueDeliveryRun{"after-issue", "fresh", stepmodel.RunPassed})
	deliverIssueRun(t, s, fresh)
	assertIssueDelivery(t, s, b, "released")
	now = now.Add(time.Hour)
	issue, err = s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	if issue.State != model.IssueOpen {
		t.Fatal("release changed issue state")
	}
	assertIssueDelivery(t, s, b, "released")
	requireOK(t, s.CloseIssue(t.Context(), action, stateport.IssueClose{ID: issue.ID, Revision: issue.Revision}))
	closed, err := s.Issue(t.Context(), issue.ID)
	requireOK(t, err)
	requireOK(t, s.ReopenIssue(t.Context(), action, stateport.IssueClose{ID: issue.ID, Revision: closed.Revision}))
	assertIssueDelivery(t, s, b, "none")
	now = now.Add(time.Hour)
	latest := deliveryRun(t, s, issueDeliveryRun{"after-reopen", "latest", stepmodel.RunPassed})
	deliverIssueRun(t, s, latest)
	assertIssueDelivery(t, s, b, "released")
	// Two manual issues on one branch retain different floors within one batch.
	newer, err := s.CreateIssue(t.Context(), action, model.Issue{Kind: model.IssueManual, Title: "new work", Upstream: "origin", Repo: old.Repo, Branch: old.Ref})
	requireOK(t, err)
	second := b
	second.IssueID = newer.ID
	got, err := readDeliveryEvidence(t, s, []stateport.IssueBranch{b, second})
	requireOK(t, err)
	if got[b] != "released" || got[second] != "none" {
		t.Fatal(got)
	}
}
