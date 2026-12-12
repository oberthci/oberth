package service_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestClaimNextOnHolderIssueAndRunAnswers(t *testing.T) {
	p := people(t)
	p.f.seed(stepmodel.RunFailed)
	v := seedRunIssue(t, p, repository, "topic")
	call, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), apicontract.IssueLockArgs{ID: v.ID, Agent: "lane"})
	_, err = execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	before, err := p.state.Issue(t.Context(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, elapsed := range []time.Duration{44 * time.Minute, 45 * time.Minute, 60 * time.Minute} {
		p.f.offset.Store(int64(elapsed))
		want := ""
		if elapsed == 45*time.Minute {
			want = fmt.Sprintf("claim #%d ends in 15m; push to keep", v.ID)
		}
		if elapsed == 60*time.Minute {
			want = fmt.Sprintf("claim #%d ended", v.ID)
		}
		checkHolderClaimAnswers(t, p, v.ID, want)
		after, err := p.state.Issue(t.Context(), v.ID)
		if err != nil || after.Lock.ExpiresAt != before.Lock.ExpiresAt {
			t.Fatal("reads renewed lease", after, err)
		}
	}
	// An authored handoff advises only that the claim ended, since pushes cannot reclaim review.
	p.f.offset.Store(int64(30 * time.Minute))
	_, err = p.state.UpdateIssue(t.Context(), stateport.Action{Actor: caller().Identity, IssueSession: model.IssueSession{Agent: "lane"}}, model.IssuePatch{ID: v.ID, WorkStatus: new(model.IssueReview)})
	if err != nil {
		t.Fatal(err)
	}
	if next := model.ClaimNext(model.Issue{ID: v.ID, State: model.IssueOpen, WorkStatus: model.IssueReview, LastWorker: &model.IssueLock{Owner: caller().Identity, EndedAt: new(p.f.c.Now())}}, caller().Identity, p.f.c.Now()); strings.Contains(next, "push") {
		t.Fatal("handoff advertised reclaim", next)
	}
}

func checkHolderClaimAnswers(t *testing.T, p *peopleFixture, id int64, want string) {
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: id})
	issue, err := execute(t.Context(), get, err)
	if err != nil {
		t.Fatal(err)
	}

	if issue.Next != want {
		t.Fatalf("next=%q want %q", issue.Next, want)
	}
	runCall, err := p.f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	run, err := execute(t.Context(), runCall, err)
	if err != nil {
		t.Fatal(err)
	}
	wait, err := p.f.s.RunWait(t.Context(), caller(), viewQuery{ID: runID}, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if want != "" && (run.Next != want || wait.Run.Next != want) {
		t.Fatal("holder run answers lost claim advice", run.Next, wait.Run.Next)
	}
	other, err := p.f.s.PrepareIssueGet(t.Context(), adminCaller(), apicontract.IssueGetArgs{ID: id})
	foreign, err := execute(t.Context(), other, err)
	if err != nil || foreign.Next != "" {
		t.Fatal("non-holder got claim advice", foreign.Next, err)
	}
}
