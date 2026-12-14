package service_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	apifake "github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

func pushClaimFixture(t *testing.T, mode string) (*peopleFixture, apicontract.Caller, model.Issue) {
	t.Helper()
	p := people(t)
	c := workerCaller()
	c.Actor.Scope = []string{":push", repository}
	p.f.store.Actors[c.Actor.Fingerprint] = c.Actor
	v, err := p.state.CreateIssue(t.Context(), stateport.Action{Actor: "owner"}, model.Issue{Kind: model.IssueManual, Upstream: "origin", Repo: repository, Title: "lane task", Body: "initial"})
	if err != nil {
		t.Fatal(err)
	}
	owner := c.Actor.Identity
	if mode == "foreign" {
		owner = "another-worker"
	}
	if mode != "unclaimed" {
		err = p.state.ChangeIssueLock(t.Context(), stateport.Action{Actor: owner}, stateport.IssueLockRequest{ID: v.ID, Owner: owner, Agent: "display-only"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if mode == "released" {
		err = p.state.ChangeIssueLock(t.Context(), stateport.Action{Actor: owner}, stateport.IssueLockRequest{ID: v.ID, Owner: owner, Agent: "display-only", Release: true})
		if err != nil {
			t.Fatal(err)
		}
	}
	if mode == "expired" {
		p.f.c.Now = func() time.Time { return at().Add(2 * time.Hour) }
		p.f.restart(t)
	}
	return p, c, v
}

func TestPushOwnedIssueClaim(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"own", "foreign", "expired", "released", "unclaimed", "scope"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			checkPushOwnedIssueClaim(t, mode)
		})
	}
}

func checkPushOwnedIssueClaim(t *testing.T, mode string) {
	t.Helper()
	p, c, v := pushClaimFixture(t, mode)
	if mode == "scope" {
		c.Actor.Scope = []string{":push", neighboringRepository}
		p.f.store.Actors[c.Actor.Fingerprint] = c.Actor
	}
	read, err := p.f.s.PrepareIssueGet(t.Context(), c, apicontract.IssueGetArgs{ID: v.ID})
	got, err := execute(t.Context(), read, err)
	checkPushClaimRead(t, mode, got, err)
	appendCall, err := p.f.s.PrepareIssueAppend(t.Context(), c, apicontract.IssueAppendArgs{ID: v.ID, Text: "progress", Agent: "different-label", Host: "different-host"})
	_, err = execute(t.Context(), appendCall, err)
	if mode == "own" {
		if err != nil {
			t.Fatal("owner append refused by display labels", err)
		}
	} else {
		if err == nil {
			t.Fatal("unowned issue changed")
		}
		if mode != "scope" && !strings.HasSuffix(publicerr.Classify(err).Remedy(), "git push oberth HEAD") {
			t.Fatal("claim refusal lacks parked push", err)
		}
	}
	stored, err := p.state.Issue(t.Context(), v.ID)
	if err != nil || strings.Contains(stored.Body, "progress") != (mode == "own") {
		t.Fatal(stored, err)
	}
}

type claimWriteBarrier struct {
	service.IssueStore
	before func()
}

func (b claimWriteBarrier) UpdateIssue(ctx context.Context, a stateport.Action, p model.IssuePatch) (model.Issue, error) {
	b.before()
	return b.IssueStore.UpdateIssue(ctx, a, p)
}

func TestPushAppendChecksClaimAtCommit(t *testing.T) {
	for _, mode := range []string{"takeover", "release", "revoke"} {
		t.Run(mode, func(t *testing.T) {
			checkPushAppendAtCommit(t, mode)
		})
	}
}

func checkPushAppendAtCommit(t *testing.T, mode string) {
	t.Helper()
	p, c, v := pushClaimFixture(t, "own")
	p.f.c.People.Issues = claimWriteBarrier{IssueStore: p.state, before: func() {
		if mode == "revoke" {
			return
		}
		q := stateport.IssueLockRequest{ID: v.ID, Owner: c.Actor.Identity, Agent: "display-only", Release: true}
		a := stateport.Action{Actor: c.Actor.Identity}
		if mode == "takeover" {
			q.Owner, q.Agent, q.Release, q.Takeover = "new-owner", "new-label", false, true
			a = stateport.Action{Actor: "new-owner", Caller: admin(), Reason: "test takeover"}
			a.Caller.Identity = "new-owner"
		}
		if err := p.state.ChangeIssueLock(t.Context(), a, q); err != nil {
			t.Fatal(err)
		}
	}}
	p.f.restart(t)
	call, err := p.f.s.PrepareIssueAppend(t.Context(), c, apicontract.IssueAppendArgs{ID: v.ID, Text: "must not commit"})
	if err != nil {
		t.Fatal("owner append did not prepare", err)
	}
	if mode == "revoke" {
		p.f.store.Actors[c.Actor.Fingerprint] = admin()
	}
	if _, err = call(t.Context()); err == nil {
		t.Fatal("stale claim append committed", mode)
	}
	got, err := p.state.Issue(t.Context(), v.ID)
	if err != nil || got.Body != "initial" {
		t.Fatal("refused append changed body", got, err)
	}
}

func TestPushIssueDiscoveryAndMutationsStayDenied(t *testing.T) {
	p, c, _ := pushClaimFixture(t, "own")
	for _, d := range apicontract.Definitions(p.f.s.Bindings()) {
		if !strings.HasPrefix(d.Name, "issue_") || d.Name == "issue_get" || d.Name == "issue_append" {
			continue
		}
		t.Run(d.Name, func(t *testing.T) {
			_, err := d.Prepare(t.Context(), c, d.NewInput())
			if err == nil || publicerr.Classify(err).Code() != publicerr.Forbidden {
				t.Fatal(fmt.Sprint(err))
			}
		})
	}
}

type claimReadBarrier struct {
	service.IssueStore
	after func()
}

func (b claimReadBarrier) IssueActivity(ctx context.Context, q stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	rows, err := b.IssueStore.IssueActivity(ctx, q)
	b.after()
	return rows, err
}
func TestPushIssueReadChecksClaimBeforeDelivery(t *testing.T) {
	p, c, v := pushClaimFixture(t, "own")
	p.f.c.People.Issues = claimReadBarrier{IssueStore: p.state, after: func() {
		if err := p.state.ChangeIssueLock(t.Context(), stateport.Action{Actor: c.Actor.Identity}, stateport.IssueLockRequest{ID: v.ID, Owner: c.Actor.Identity, Agent: "display-only", Release: true}); err != nil {
			t.Fatal(err)
		}
	}}
	p.f.restart(t)
	call, err := p.f.s.PrepareIssueGet(t.Context(), c, apicontract.IssueGetArgs{ID: v.ID, Activity: "all"})
	got, err := execute(t.Context(), call, err)
	if err == nil || got.Body != "" {
		t.Fatal("released claim disclosed at delivery", got, err)
	}
}

func TestPushClaimHTTPAndMCP(t *testing.T) {
	for _, mode := range []string{"own", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			checkPushClaimTransport(t, mode)
		})
	}
}

func checkPushClaimTransport(t *testing.T, mode string) {
	t.Helper()
	p, c, v := pushClaimFixture(t, mode)
	c.CredentialID = "claim-test"
	server := serviceHTTPServer(t, p.f, apifake.NewAuth(c))
	w := scopedHTTPRequest(server, "GET", fmt.Sprintf("/api/issues/%d", v.ID), "")
	want := 200
	if mode != "own" {
		want = 403
	}
	if w.Code != want {
		t.Fatal("HTTP ownership", w.Code, w.Body.String())
	}
	for _, tool := range []string{"issue_get", "issue_append"} {
		args := fmt.Sprintf(`{"id":%d}`, v.ID)
		if tool == "issue_append" {
			args = fmt.Sprintf(`{"id":%d,"text":"transport progress"}`, v.ID)
		}
		body := scopeMCPBody(t, scopedMCPRequest(server, tool, args))
		if strings.Contains(body, `"code":"forbidden"`) != (mode != "own") {
			t.Fatal("MCP ownership", body)
		}
		if mode == "own" && !strings.Contains(body, "initial") {
			t.Fatal("MCP body missing", body)
		}
	}
}

func checkPushClaimRead(t *testing.T, mode string, got model.Issue, err error) {
	t.Helper()
	if mode == "own" {
		if err != nil || got.Body != "initial" {
			t.Fatal("owned claim unreadable", got, err)
		}
	} else if err == nil {
		t.Fatal("unowned issue disclosed", got)
	}
}
