package service_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestRunIssuesMatchBranchAndReadScope(t *testing.T) {
	t.Parallel()
	for _, real := range []bool{false, true} {
		t.Run(fmt.Sprint(real), func(t *testing.T) {
			t.Parallel()
			checkRunIssues(t, real)
		})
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
	hidden := seedGlobalRunIssue(t, p, real)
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
	adminLinks := readRunIssueLinksAs(t, p, adminCaller())
	if len(adminLinks) != 2 || adminLinks[0].ID != hidden.ID || adminLinks[1].ID != own.ID {
		t.Fatal("unscoped admin must see both links", adminLinks)
	}
	assertRunIssueScope(t, p, own)
	assertRunIssueBounds(t, p)
	assertNoIssueReader(t, p)
}

func assertNoIssueReader(t *testing.T, p *peopleFixture) {
	t.Helper()
	p.f.c.People.Issuer = nil
	// Partial People configurations are rejected before any run_get can read them.
	if invalid, err := service.New(t.Context(), p.f.c); err == nil || invalid != nil {
		t.Fatal("service with issues but no issuer was constructed", err)
	}
	p.f.c.People = service.People{}
	p.f.restart(t)
	if got := readRunIssueLinks(t, p); len(got) != 0 {
		t.Fatal("issues without issue read access", got)
	}
}

func seedGlobalRunIssue(t *testing.T, p *peopleFixture, real bool) model.Issue {
	t.Helper()
	// The writer rejects new cross-upstream records. Seed imported metadata to
	// pin the independent read boundary even for an already stored record.
	hidden := seedRunIssue(t, p, repository, "topic")
	hidden.Upstream = "global"
	if real {
		raw, err := sql.Open("sqlite", p.path)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		body, err := json.Marshal(hidden)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = raw.ExecContext(t.Context(), `UPDATE issues SET upstream='global',value=? WHERE id=?`, string(body), hidden.ID); err != nil {
			t.Fatal(err)
		}
	} else {
		p.f.store.native.SeedIssue(hidden)
	}
	return hidden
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
	return readRunIssueLinksAs(t, p, workerCaller())
}

func readRunIssueLinksAs(t *testing.T, p *peopleFixture, caller apicontract.Caller) []apicontract.RunIssue {
	t.Helper()
	call, err := p.f.s.PrepareRunGet(t.Context(), caller, apicontract.RunGetArgs{ID: runID})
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
	scoped, more, err := p.f.c.People.Issues.RunIssuesForRun(t.Context(), stateport.IssueScope{Upstreams: []string{"private"}}, stateport.IssueBranch{Repo: repository, Ref: "refs/heads/topic"}, runID)
	if err != nil || len(scoped) != 0 || more {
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

func TestAcceptedCommitMentionsReachRunRecord(t *testing.T) {
	p := people(t)
	p.f.c.Runs = p.state
	p.f.restart(t)
	own := seedRunIssue(t, p, repository, "different")
	foreign := seedRunIssue(t, p, "origin/team/neighbor", "batch")
	actor := workerCaller().Actor
	request := model.CIRequest{ReceiveID: "mention-receive", Repo: repository, Ref: "refs/heads/batch", ObjectSHA: head, CommitSHA: new(head),
		Actor: actor, Trigger: model.TriggerBranch}
	calls := 0
	ctx := model.WithReceiveIssueLookup(t.Context(), func(_ context.Context, got model.CIRequest) []int64 {
		calls++
		if got.ReceiveID != request.ReceiveID || got.Ref != request.Ref {
			t.Fatalf("issue lookup did not use the received commit: %+v", got)
		}
		return []int64{own.ID, foreign.ID}
	})
	input := stateport.BatchAcceptance{ReceiveID: request.ReceiveID, Repository: repository, Actor: actor,
		Runs: []stateport.Acceptance{{Request: request, Prepared: landedAdmission(t, runID, request)}}}
	_, err := p.f.s.Accept(ctx, input)
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got := readRunIssueLinks(t, p)
		if len(got) != 1 || got[0].ID != own.ID || calls != 1 {
			t.Fatalf("run issue links = %v, Git lookup calls = %d", got, calls)
		}
	}
	call, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: own.ID, Activity: "6h"})
	issue, err := execute(t.Context(), call, err)
	if err != nil || issue.View != model.IssueViewInProgress || !slices.ContainsFunc(issue.Activity, func(row model.IssueActivity) bool {
		return row.Kind == "run" && row.RunID == runID
	}) {
		t.Fatalf("issue did not show the active run: %+v, %v", issue.Activity, err)
	}
}
