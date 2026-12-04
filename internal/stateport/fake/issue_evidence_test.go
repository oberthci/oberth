package fake

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueEvidenceFakeReadsExistingFacts(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	b := stateport.IssueBranch{Repo: "origin/team/repo", Ref: "refs/heads/topic"}
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: b.Repo, Ref: b.Ref, CreatedAt: now, Status: stepmodel.RunPassed}, Origin: model.RunOrigin{RunCause: model.RunCause{Actor: "pusher"}, ResumedFrom: "old"}})
	p := model.Promotion{ID: "promotion", Repo: b.Repo, SourceRunID: "run", SourceRef: b.Ref, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed, Actor: "promoter"}
	f.data.promotions[p.ID] = p
	f.data.publications["land"] = model.Publication{ID: "land", Repo: b.Repo, Ref: p.TargetRef, PromotionID: p.ID, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered}
	f.data.publications["push"] = model.Publication{ID: "push", Repo: b.Repo, RunID: "run", Ref: b.Ref, CreatedAt: now, Actor: "pusher", Status: model.PublicationDelivered}
	got, err := f.IssueDeliveries(t.Context(), []stateport.IssueBranch{b})
	if err != nil || got[b] != "landed" {
		t.Fatal(got, err)
	}
	f.data.publications["release"] = model.Publication{Repo: b.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{CommitSHA: "result"}}
	got, err = f.IssueDeliveries(t.Context(), []stateport.IssueBranch{b})
	if err != nil || got[b] != "released" {
		t.Fatal(got, err)
	}
	f.SeedEvent(model.AgentEvent{Repo: b.Repo, RunID: "run", Kind: "run.held", At: now.Add(-time.Hour)})
	f.SeedEvent(model.AgentEvent{Repo: b.Repo, RunID: "run", PromotionID: p.ID, Kind: "promotion.finished", At: now})
	q := stateport.IssueActivityQuery{IssueBranch: b, Since: now.Add(-6 * time.Hour), Until: now}
	rows, err := f.IssueActivity(t.Context(), q)
	if err != nil || len(rows) != 5 || rows[4].Kind != "hold" {
		t.Fatal(rows, err)
	}
	q.Ref = "refs/heads/unrelated"
	rows, err = f.IssueActivity(t.Context(), q)
	if err != nil || len(rows) != 0 {
		t.Fatal(rows, err)
	}
	if len(f.Audits()) != 0 {
		t.Fatal("observations wrote audit")
	}
}
