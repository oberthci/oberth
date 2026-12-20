package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func seedWorkspacePromotion(t *testing.T, p *peopleFixture, branch string, release bool) {
	t.Helper()
	port, ok := p.f.c.People.Issues.(contracttest.MovingPort)
	if !ok {
		t.Fatal("issue owner lacks release protocol")
	}
	p.f.offset.Add(int64(time.Hour))
	b := batch(t)
	id := "run-" + branch
	sha := strings.Repeat("a", 40)
	if release {
		sha = strings.Repeat("b", 40)
	}
	b.ReceiveID = id
	b.Runs[0].Request.ReceiveID = id
	b.Runs[0].Request.Ref = "refs/heads/" + branch
	b.Runs[0].Request.CommitSHA = &sha
	b.Runs[0].Request.ObjectSHA = sha
	b.Runs[0].Prepared = landedAdmission(t, id, b.Runs[0].Request)
	b.Runs[0].Actions = nil
	b.Runs[0].Events = nil
	b.Received = []model.CIRequest{b.Runs[0].Request.Clone()}
	if _, err := port.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	a := stateport.Action{Actor: "worker"}
	prom := model.Promotion{ID: "p-" + branch, Repo: repository, SourceRunID: id, SourceSHA: sha, SourceRef: b.Runs[0].Request.Ref, TargetRef: "refs/heads/main", ResultSHA: sha, Actor: a.Actor, Caller: workerCaller().Actor}
	if err := port.PreparePromotion(t.Context(), a, prom); err != nil {
		t.Fatal(err)
	}
	if err := port.FinishPromotion(t.Context(), a, stateport.PromotionUpdate{ID: prom.ID, Revision: 1, Status: model.PromotionPassed}); err != nil {
		t.Fatal(err)
	}
	pub := model.Publication{ID: "pub-" + branch, Repo: repository, PromotionID: prom.ID, Ref: prom.TargetRef, ObjectSHA: sha, CommitSHA: &sha, Actor: a.Actor}
	if err := port.PreparePublication(t.Context(), a, stateport.PublicationIntent{Publication: pub}); err != nil {
		t.Fatal(err)
	}
	attempt, err := port.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: pub.ID})
	if err != nil {
		t.Fatal(err)
	}
	result := stateport.PublicationResult{ID: pub.ID, Attempt: attempt.Attempts, Delivered: true}

	if err = port.SettlePublication(t.Context(), a, result); err != nil {
		t.Fatal(err)
	}
	if release {
		seedWorkspaceRelease(t, port, sha)
	}
}

func seedWorkspaceRelease(t *testing.T, port contracttest.MovingPort, sha string) {
	t.Helper()
	b := batch(t)
	id := "release-tag"
	b.ReceiveID = id
	b.Runs[0].Request.ReceiveID = id
	b.Runs[0].Request.Ref = "refs/tags/v1.0.0"
	b.Runs[0].Request.Trigger = model.TriggerTag
	b.Runs[0].Request.ObjectSHA = sha
	b.Runs[0].Request.CommitSHA = &sha
	b.Runs[0].Prepared = landedAdmission(t, id, b.Runs[0].Request)
	b.Runs[0].Release = true
	b.Runs[0].Actions = nil
	b.Runs[0].Events = nil
	b.Received = []model.CIRequest{b.Runs[0].Request.Clone()}
	result, err := port.AcceptBatch(t.Context(), b)
	if err != nil {
		t.Fatal(err)
	}
	r := result.Runs[0]
	a := stateport.Action{Actor: "worker"}
	if err = port.Finish(t.Context(), a, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed}); err != nil {
		t.Fatal(err)
	}
	pub := model.Publication{ID: "release-pub", Repo: repository, Ref: r.Ref, RunID: r.ID, ObjectSHA: sha, CommitSHA: &sha, Actor: a.Actor}
	if err = port.PreparePublication(t.Context(), a, stateport.PublicationIntent{Publication: pub}); err != nil {
		t.Fatal(err)
	}
	if _, err = port.StartPublicationAttempt(t.Context(), a, stateport.PublicationAttempt{ID: pub.ID}); err != nil {
		t.Fatal(err)
	}
	receipt := model.ReleaseReceipt{Tag: r.Ref, CommitSHA: sha, RunID: r.ID, PublicationID: pub.ID}
	if err = port.SettlePublication(t.Context(), a, stateport.PublicationResult{ID: pub.ID, Attempt: 1, Delivered: true, Release: &receipt}); err != nil {
		t.Fatal(err)
	}
}

func TestIssueBranchArgumentsValidateAndUpdate(t *testing.T) {
	p := people(t)
	for _, q := range []apicontract.IssueCreateArgs{
		{Branch: "topic"}, {Repo: repository, Branch: "topic..old"}, {Repo: repository, Branch: "refs/tags/v1"},
	} {
		q.Title, q.Body = "work", new("body")
		call, err := p.f.s.PrepareIssueCreate(t.Context(), workerCaller(), q)
		if _, err = execute(t.Context(), call, err); err == nil {
			t.Fatal("invalid branch accepted", q)
		}
	}
	v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "work", Repo: repository, Branch: "topic"})
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Branch: new("next")})
	result, err := execute(t.Context(), call, err)
	if err != nil || result.Issue.Branch != "refs/heads/next" {
		t.Fatal(result, err)
	}
	call, err = p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Repo: new(""), Branch: new("")})
	result, err = execute(t.Context(), call, err)
	if err != nil || result.Issue.Repo != "" || result.Issue.Branch != "" {
		t.Fatal(result, err)
	}
}
