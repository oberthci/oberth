package contracttest

import (
	"context"
	"testing"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
)

// IssueLinkPort is the explicit-link mutation boundary shared by both stores.
type IssueLinkPort interface {
	CreateIssue(context.Context, stateport.Action, model.Issue) (model.Issue, error)
	UpdateIssue(context.Context, stateport.Action, model.IssuePatch) (model.Issue, error)
}

// IssueLinkFixture provides a released head and a reader opened after deletion.
type IssueLinkFixture struct {
	Writer     RunPort
	Reopen     func(*testing.T) IssueLinkPort
	Received   model.CIRequest
	ReleasedIn string
}

// IssueExplicitLinkRespectsReceiveDeletion requires current refs for old releases.
// reopen supplies the reader after deletion; receipt writes stay on the original port.
func IssueExplicitLinkRespectsReceiveDeletion(t *testing.T, f IssueLinkFixture) {
	t.Helper()
	received := f.Received
	q := received.Clone()
	q.ReceiveID, q.PreviousSHA = "delete-released-ref", received.ObjectSHA
	q.ObjectSHA, q.CommitSHA = "", nil
	deletion := stateport.BranchDeletion{Request: q, Publication: model.Publication{ID: q.ReceiveID, Repo: q.Repo, Ref: q.Ref, Actor: q.Actor.Identity, PreviousSHA: new(q.PreviousSHA)}}
	_, err := f.Writer.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Deletions: []stateport.BranchDeletion{deletion}})
	mustRun(t, err)
	reader := f.Reopen(t)
	a := stateport.Action{Actor: "operator"}
	issue, err := reader.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "explicit current ref", Upstream: "origin"})
	mustRun(t, err)
	linked, err := reader.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Repo: &received.Repo, Branch: &received.Ref})
	mustRun(t, err)
	if linked.State != model.IssueOpen || linked.ReleasedIn != "" {
		t.Fatal("deleted ref accepted its historical release", linked)
	}
	q = received.Clone()
	q.ReceiveID, q.PreviousSHA = "recreate-released-ref", ""
	_, err = f.Writer.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: q.Repo, Actor: q.Actor, Received: []model.CIRequest{q}})
	mustRun(t, err)
	linked, err = reader.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Branch: &received.Ref})
	mustRun(t, err)
	if linked.State != model.IssueClosed || linked.ReleasedIn != f.ReleasedIn {
		t.Fatal("recreated current ref lost explicit historical release acceptance", linked)
	}
}
