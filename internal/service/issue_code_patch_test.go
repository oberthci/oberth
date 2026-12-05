package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestIssueCodePatchRequiresManual(t *testing.T) {
	p := people(t)
	p.f.c.Runs, p.f.c.Catalog, p.f.c.Events = p.state, p.state, p.state
	p.f.restart(t)
	runs := acceptCISequence(t, p)
	if err := p.f.s.Finished(t.Context(), service.FinishedRun{RunID: runs[0].ID, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	ci := ciIssue(t, p)
	milestone := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "group", Kind: "milestone", Upstream: "origin"})
	for _, issue := range []model.Issue{ci, milestone} {
		assertCodePatchRefused(t, p, issue)
	}
	if err := p.f.s.Finished(t.Context(), service.FinishedRun{RunID: runs[1].ID, Status: stepmodel.RunFailed}); err != nil {
		t.Fatal(err)
	}
	if got := ciIssue(t, p); got.ID != ci.ID || got.Branch != ci.Branch || got.CIWorkID != runs[1].ID {
		t.Fatal("CI detached", got)
	}
}

func TestIssueUpstreamMoveChecksExistingRepository(t *testing.T) {
	for _, real := range []bool{false, true} {
		p := issueUpstreamPeople(t, real)
		v := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "work", Repo: repository, Branch: "topic"})
		call, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Upstream: new("other")})
		if err == nil || call != nil {
			t.Fatal("prepared mismatched upstream", err)
		}
		call, err = p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Upstream: new("origin")})
		if _, err = execute(t.Context(), call, err); err != nil {
			t.Fatal(err)
		}
	}
}

func assertCodePatchRefused(t *testing.T, p *peopleFixture, issue model.Issue) {
	t.Helper()
	for _, patch := range []apicontract.IssueUpdateArgs{{Repo: new("")}, {Repo: new(repository)}, {Branch: new("")}, {Branch: new("elsewhere")}} {
		patch.ID = issue.ID
		call, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), patch)
		if err == nil || call != nil {
			t.Fatal("prepared code edit", patch, err)
		}
		problem := publicerr.Classify(err)
		if problem.Reason() != "code requires a manual issue" || len(problem.Reason()) > 40 || !strings.Contains(problem.Detail, "issue_update") {
			t.Fatal(problem)
		}
	}
}
