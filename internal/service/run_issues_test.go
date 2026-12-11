package service_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunIssuesMatchBranchAndReadScope(t *testing.T) {
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) { checkRunIssues(t, real) })
	}
}

func checkRunIssues(t *testing.T, real bool) {
	p := people(t)
	if !real {
		p.f.c.People.Issues = p.f.store.native
		p.f.restart(t)
	}
	p.f.seed(stepmodel.RunFailed)
	own := seedRunIssue(t, p, repository, "topic")
	seedRunIssue(t, p, repository, "other")
	seedRunIssue(t, p, "origin/team/neighbor", "topic")
	seedRunIssue(t, p, "private/team/widget", "topic")
	closed := seedRunIssue(t, p, repository, "topic")
	if err := p.f.c.People.Issues.CloseIssue(t.Context(), stateport.Action{Actor: admin().Identity}, stateport.IssueClose{ID: closed.ID, Revision: closed.Revision}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 55; i++ {
		seedRunIssue(t, p, repository, fmt.Sprint("unrelated-", i))
	}
	got := readRunIssueLinks(t, p)
	if len(got) != 1 || got[0].ID != own.ID || got[0].Title != own.Title {
		t.Fatalf("matched=%+v want=%d", got, own.ID)
	}
	assertRunIssueScope(t, p, own)
	assertRunIssueBounds(t, p)
	p.f.c.People = service.People{}
	p.f.restart(t)
	if got := readRunIssueLinks(t, p); len(got) != 0 {
		t.Fatal("issues without issue read access", got)
	}
}

func seedRunIssue(t *testing.T, p *peopleFixture, repo, branch string) model.Issue {
	t.Helper()
	upstream, _, _ := strings.Cut(repo, "/")
	v, err := p.f.c.People.Issues.CreateIssue(t.Context(), stateport.Action{Actor: admin().Identity}, model.Issue{Kind: model.IssueManual, Title: "Linked task", Repo: repo, Branch: branch, Upstream: upstream})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func readRunIssueLinks(t *testing.T, p *peopleFixture) []apicontract.RunIssue {
	t.Helper()
	call, err := p.f.s.PrepareRunGet(t.Context(), workerCaller(), apicontract.RunGetArgs{ID: runID})
	run, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	var wire struct {
		Issues []apicontract.RunIssue `json:"issues"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	return wire.Issues
}

func assertRunIssueScope(t *testing.T, p *peopleFixture, own model.Issue) {
	t.Helper()
	scoped, err := p.f.c.People.Issues.RunIssues(t.Context(), stateport.IssueScope{Upstreams: []string{"private"}}, stateport.IssueBranch{Repo: repository, Ref: "refs/heads/topic"})
	if err != nil || len(scoped) != 0 {
		t.Fatal("issue scope widened", scoped, err)
	}
	unchanged, err := p.f.c.People.Issues.ScopedIssue(t.Context(), stateport.IssueScope{Upstreams: []string{"origin"}}, own.ID)
	if err != nil || unchanged.Revision != own.Revision {
		t.Fatal("run read changed issue", unchanged, err)
	}
}

func assertRunIssueBounds(t *testing.T, p *peopleFixture) {
	t.Helper()
	var newest model.Issue
	for i := 0; i < 52; i++ {
		newest = seedRunIssue(t, p, repository, "topic")
	}
	got := readRunIssueLinks(t, p)
	if len(got) != 50 || got[0].ID != newest.ID || got[49].ID != newest.ID-49 {
		t.Fatal("issue references are not bounded newest first", got)
	}
	run, err := p.f.store.native.Run(t.Context(), runID)
	if err != nil {
		t.Fatal(err)
	}
	run.Ref = "refs/tags/topic"
	p.f.store.native.SeedRun(run)
	if got := readRunIssueLinks(t, p); len(got) != 0 {
		t.Fatal("tag matched an issue branch", got)
	}
	run.Ref = "refs/heads/topic"
	p.f.store.native.SeedRun(run)
}
