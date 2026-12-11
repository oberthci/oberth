package fake

import (
	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
	"time"
)

func TestIssueExplicitLinkReceivedHead(t *testing.T) {
	for _, scenario := range []string{"released", "no receive", "new receive without run", "live head mismatch"} {
		t.Run(scenario, func(t *testing.T) { checkExplicitLinkReceivedHead(t, scenario) })
	}
}

func TestIssueExplicitLinkRespectsReceiveDeletion(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	repo, ref, sha := "origin/team/repo", "refs/heads/topic", strings.Repeat("a", 40)
	f.SeedRepository(stateport.Repository{ID: 1, Canonical: repo, Upstream: "origin"})
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: repo, Ref: ref, CommitSHA: &sha, Status: stepmodel.RunPassed, CreatedAt: now}})
	f.data.promotions["p"] = model.Promotion{ID: "p", Repo: repo, SourceRef: ref, SourceSHA: sha, ResultSHA: sha, TargetRef: "refs/heads/main", Status: model.PromotionPassed}
	f.data.publications["land"] = model.Publication{Repo: repo, PromotionID: "p", Ref: "refs/heads/main", ObjectSHA: sha, CommitSHA: &sha, Status: model.PublicationDelivered}
	f.data.publications["release"] = model.Publication{Repo: repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "refs/tags/v1", CommitSHA: sha}}
	who := actor.Actor{Identity: "operator", AuthMethod: "cert"}
	q := model.CIRequest{ReceiveID: "latest", Repo: repo, Ref: ref, Actor: who, ObjectSHA: sha, CommitSHA: &sha}
	_, err := f.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: repo, Actor: who, Received: []model.CIRequest{q}})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Hour)
	contracttest.IssueExplicitLinkRespectsReceiveDeletion(t, contracttest.IssueLinkFixture{Writer: f, Received: q, ReleasedIn: "refs/tags/v1", Reopen: func(*testing.T) contracttest.IssueLinkPort { return f }})
}
func checkExplicitLinkReceivedHead(t *testing.T, scenario string) {
	t.Helper()
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	repo, ref, sha := "origin/team/repo", "refs/heads/topic", strings.Repeat("a", 40)
	f.SeedRepository(stateport.Repository{ID: 1, Canonical: repo, Upstream: "origin"})
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: repo, Ref: ref, CommitSHA: &sha, Status: stepmodel.RunPassed, CreatedAt: now}})
	f.data.promotions["p"] = model.Promotion{ID: "p", Repo: repo, SourceRef: ref, SourceSHA: sha, ResultSHA: sha, TargetRef: "refs/heads/main", Status: model.PromotionPassed}
	f.data.publications["land"] = model.Publication{Repo: repo, PromotionID: "p", Ref: "refs/heads/main", ObjectSHA: sha, CommitSHA: &sha, Status: model.PublicationDelivered}
	f.data.publications["release"] = model.Publication{Repo: repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{Tag: "refs/tags/v1", CommitSHA: sha}}
	who := actor.Actor{Identity: "operator", AuthMethod: "cert"}
	q := model.CIRequest{ReceiveID: "latest", Repo: repo, Ref: ref, Actor: who, ObjectSHA: sha, CommitSHA: &sha}
	if scenario == "new receive without run" {
		q.ObjectSHA = strings.Repeat("b", 40)
		q.CommitSHA = &q.ObjectSHA
	}
	if scenario != "no receive" {
		if _, err := f.AcceptBatch(t.Context(), stateport.BatchAcceptance{ReceiveID: q.ReceiveID, Repository: repo, Actor: who, Received: []model.CIRequest{q}}); err != nil {
			t.Fatal(err)
		}
	}
	now = now.Add(time.Hour)
	a := stateport.Action{Actor: who.Identity}
	if scenario == "live head mismatch" {
		a.IssueHead = &stateport.ReceivedRef{Repo: repo, Ref: ref, ObjectSHA: strings.Repeat("c", 40)}
	}
	issue, err := f.CreateIssue(t.Context(), a, model.Issue{Title: "link", Kind: model.IssueManual, Upstream: "origin", Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	linked, err := f.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Branch: &ref})
	want := model.IssueOpen
	if scenario == "released" {
		want = model.IssueClosed
	}
	if err != nil || linked.State != want {
		t.Fatal("wrong head accepted", linked, err)
	}
	if want == model.IssueClosed {
		assertFakeLinkedDelivery(t, f, stateport.IssueBranch{Repo: repo, Ref: ref, IssueID: linked.ID}, "released")
	}
}
