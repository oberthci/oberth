package service_test

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueWorkspaceDeliveryAcrossPages(t *testing.T) {
	t.Parallel()
	p := issueUpstreamPeople(t, true)
	p.f.restart(t)
	root := seedWorkspaceDeliveries(t, p)
	seedWorkspacePromotion(t, p, "merged", false)
	seedWorkspacePromotion(t, p, "released", true)
	page := workspaceRead(t, p, apicontract.IssueListArgs{Milestone: root.ID, Limit: 1})
	want := model.IssueCounts{Medium: 136, Open: 136, Closed: 69, Backlog: 68, Merged: 68, Views: map[string]int{"backlog": 68, "closed": 69, "merged": 68}}
	if !reflect.DeepEqual(page.Counts, want) || page.Total != 136 || page.Finished.Count != 68 || page.Finished.OldestAt == nil {
		t.Fatal(page)
	}
	for _, m := range page.Workspace.Milestones {
		if m.Counts == nil || !reflect.DeepEqual(*m.Counts, want) {
			t.Fatal("milestone progress differs", m)
		}
	}
	checkWorkspaceDeliveryPages(t, p, root.ID)
}

func checkWorkspaceDeliveryPages(t *testing.T, p *peopleFixture, milestone int64) {
	t.Helper()
	q := apicontract.IssueListArgs{Milestone: milestone, WorkStatus: "merged", Limit: 1}
	first := workspaceRead(t, p, q)
	if first.Total != 68 || first.Issues[0].Delivery != "merged" || first.NextBefore == 0 {
		t.Fatal(first)
	}
	q.Before = first.NextBefore
	second := workspaceRead(t, p, q)
	if second.Offset != 1 || second.NextAfter == 0 || second.Issues[0].ID >= first.Issues[0].ID {
		t.Fatal(second)
	}
	q.Before, q.After = 0, second.NextAfter
	back := workspaceRead(t, p, q)
	if back.Offset != 0 || back.Issues[0].ID != first.Issues[0].ID {
		t.Fatal(back)
	}
	checkEmptyWorkspaceDelivery(t, p, q, first.Issues[0].ID)
}

func seedWorkspaceDeliveries(t *testing.T, p *peopleFixture) model.Issue {
	t.Helper()
	root := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Root", Kind: "milestone", Upstream: "origin"})
	child := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "Child", Kind: "milestone", Upstream: "origin", Milestones: []int64{root.ID}})
	var first model.Issue
	for i := range 205 {
		v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: fmt.Sprintf("Task %d", i), Repo: repository, Branch: []string{"merged", "released", "todo"}[i%3], Milestones: []int64{child.ID}})
		if i == 0 {
			first = v
		}
	}
	closeCall, err := p.f.s.PrepareIssueClose(t.Context(), adminCaller(), apicontract.IssueCloseArgs{ID: first.ID})
	if _, err = execute(t.Context(), closeCall, err); err != nil {
		t.Fatal(err)
	}
	return root
}

func checkEmptyWorkspaceDelivery(t *testing.T, p *peopleFixture, q apicontract.IssueListArgs, firstID int64) {
	t.Helper()
	q.After = firstID + 1000
	empty := workspaceRead(t, p, q)
	if len(empty.Issues) != 0 || empty.Total != 68 || empty.Offset != 0 {
		t.Fatal(empty)
	}
	q.After, q.WorkStatus = 0, "backlog"
	todo := workspaceRead(t, p, q)
	if todo.Total != 68 || todo.Issues[0].Delivery != "none" {
		t.Fatal(todo)
	}
	q.WorkStatus, q.Unassigned = "", true
	none := workspaceRead(t, p, q)
	if none.Total != 0 {
		t.Fatal(none)
	}
}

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
