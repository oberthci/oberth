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
	p := model.Promotion{ID: "promotion", Repo: b.Repo, SourceRunID: "run", SourceRef: b.Ref, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed, Actor: "promoter", FinishedAt: &now}
	f.data.promotions[p.ID] = p
	f.data.publications["land"] = model.Publication{ID: "land", Repo: b.Repo, Ref: p.TargetRef, PromotionID: p.ID, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered}
	f.data.publications["push"] = model.Publication{ID: "push", Repo: b.Repo, RunID: "run", Ref: b.Ref, CreatedAt: now, Actor: "pusher", Status: model.PublicationDelivered}
	got := f.data.issueDelivery(b)
	if got != "landed" {
		t.Fatal(got)
	}
	f.data.publications["release"] = model.Publication{Repo: b.Repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{CommitSHA: "result"}}
	got = f.data.issueDelivery(b)
	if got != "released" {
		t.Fatal(got)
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

func TestIssueDeliveryFakeOpeningFloors(t *testing.T) {
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	b := stateport.IssueBranch{Repo: "origin/team/repo", Ref: "refs/heads/topic"}
	seed := func(id string, status stepmodel.RunStatus) stateport.Run {
		f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: id, Repo: b.Repo, Ref: b.Ref, CommitSHA: new(id), Status: status, CreatedAt: now}})
		return f.data.runs[id]
	}
	red := seed("red", stepmodel.RunFailed)
	if err := f.data.recordProjection(red, now); err != nil {
		t.Fatal(err)
	}
	b.IssueID = 1
	green := seed("green", stepmodel.RunPassed)
	if err := f.data.recordProjection(green, now); err != nil {
		t.Fatal(err)
	}
	p := model.Promotion{ID: "p", Repo: b.Repo, SourceRef: b.Ref, SourceRunID: green.ID, SourceSHA: *green.CommitSHA, TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	f.data.promotions[p.ID] = p
	f.data.publications["land"] = model.Publication{Repo: b.Repo, PromotionID: p.ID, Ref: p.TargetRef, ObjectSHA: p.ResultSHA, CommitSHA: new(p.ResultSHA), Status: model.PublicationDelivered}
	assertFakeIssueDelivery(t, f, b, "none")
	reopened := seed("reopened", stepmodel.RunFailed)
	if err := f.data.recordProjection(reopened, now); err != nil {
		t.Fatal(err)
	}
	assertFakeIssueDelivery(t, f, b, "none")
	now = now.Add(time.Hour)
	manual, err := f.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Kind: model.IssueManual, Title: "manual", Upstream: "origin", Repo: b.Repo, Branch: b.Ref})
	if err != nil {
		t.Fatal(err)
	}
	b.IssueID = manual.ID
	assertFakeIssueDelivery(t, f, b, "none")
	now = now.Add(time.Hour)
	source := seed("fresh", stepmodel.RunPassed)
	p.SourceRunID, p.SourceSHA = source.ID, *source.CommitSHA
	f.data.promotions[p.ID] = p
	assertFakeIssueDelivery(t, f, b, "landed")
	closeRequest := stateport.IssueClose{ID: manual.ID, Revision: manual.Revision}
	if err := f.CloseIssue(t.Context(), stateport.Action{Actor: "worker"}, closeRequest); err != nil {
		t.Fatal(err)
	}
	closeRequest.Revision++
	now = now.Add(time.Hour)
	if err := f.ReopenIssue(t.Context(), stateport.Action{Actor: "worker"}, closeRequest); err != nil {
		t.Fatal(err)
	}
	assertFakeIssueDelivery(t, f, b, "none")
}

func assertFakeIssueDelivery(t *testing.T, f *Runs, b stateport.IssueBranch, want string) {
	t.Helper()
	got := f.data.issueDelivery(b)
	if got != want {
		t.Fatal(got)
	}
}

func TestIssueLinkReleasedBranchClosesAndReleasesClaim(t *testing.T) {
	now := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)
	f := NewRuns(func() time.Time { return now })
	a := stateport.Action{Actor: "worker"}
	repo := "origin/team/repo"
	issue, err := f.CreateIssue(t.Context(), a, model.Issue{Title: "link released", Kind: model.IssueManual, Upstream: "origin", Repo: repo})
	if err != nil {
		t.Fatal(err)
	}
	if err = f.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: issue.ID, Owner: a.Actor}); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	f.SeedRun(stateport.Run{RunSummary: stepmodel.RunSummary{ID: "run", Repo: repo, Ref: "refs/heads/topic", CommitSHA: new("sha"), CreatedAt: now, Status: stepmodel.RunPassed}})
	f.data.receivedHeads[repo+"\x00refs/heads/topic"] = receivedEvidence{ObjectSHA: "sha"}
	f.data.promotions["p"] = model.Promotion{ID: "p", Repo: repo, SourceRunID: "run", SourceSHA: "sha", SourceRef: "refs/heads/topic", TargetRef: "refs/heads/main", ResultSHA: "result", Status: model.PromotionPassed}
	f.data.publications["land"] = model.Publication{ID: "land", Repo: repo, PromotionID: "p", Ref: "refs/heads/main", ObjectSHA: "result", CommitSHA: new("result"), Status: model.PublicationDelivered}
	f.data.publications["release"] = model.Publication{ID: "release", Repo: repo, Status: model.PublicationDelivered, Release: &model.ReleaseReceipt{CommitSHA: "result"}}
	linked, err := f.UpdateIssue(t.Context(), a, model.IssuePatch{ID: issue.ID, Branch: new("topic")})
	if err != nil || linked.State != model.IssueClosed || linked.Lock != nil {
		t.Fatal(linked, err)
	}
	assertFakeReleasedClaim(t, f, issue.ID)
}

func assertFakeReleasedClaim(t *testing.T, f *Runs, id int64) {
	t.Helper()
	released := 0
	for _, e := range f.data.events {
		if e.Kind == string(model.EventIssueReleased) && e.IssueID == id {
			released++
			rows := stateport.IssueEventActivity(e)
			if len(rows) != 1 || rows[0].Kind != "holder" || rows[0].Summary != "Holder: none" {
				t.Fatal("normal holder release missing", e)
			}
		}
	}
	if released != 1 {
		t.Fatal("release event count", released)
	}
}
