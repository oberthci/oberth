package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type issueEvidenceSpy struct {
	service.IssueStore
	deliveryCalls int
	branches      []stateport.IssueBranch
	activityCalls []stateport.IssueActivityQuery
}

func (s *issueEvidenceSpy) IssueDeliveries(ctx context.Context, b []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	s.deliveryCalls++
	s.branches = b
	return s.IssueStore.IssueDeliveries(ctx, b)
}
func (s *issueEvidenceSpy) IssueActivity(ctx context.Context, q stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	s.activityCalls = append(s.activityCalls, q)
	return s.IssueStore.IssueActivity(ctx, q)
}

func evidenceIssue(t *testing.T, p *peopleFixture, repo string) model.Issue {
	t.Helper()
	v, err := p.f.c.People.Issues.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Title: "Branch work", Kind: model.IssueManual, Upstream: "origin", Repo: repo, Branch: "topic"})
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestIssueEvidenceBatchAndRepositoryAuthorization(t *testing.T) {
	p := people(t)
	spy := &issueEvidenceSpy{IssueStore: p.state}
	p.f.c.People.Issues = spy
	p.f.restart(t)
	first := evidenceIssue(t, p, repository)
	evidenceIssue(t, p, repository)
	// An issue's upstream visibility is not authority for its linked code.
	hidden := evidenceIssue(t, p, "private/team/repo")
	call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
	}
	if spy.deliveryCalls != 1 || len(spy.branches) != 2 || spy.branches[0].Repo != repository || spy.branches[0].Ref != "refs/heads/topic" {
		t.Fatal("not batched by visible issue", spy)
	}
	if len(page.Issues) != 3 || page.Issues[0].Delivery != "" || page.Issues[1].Delivery != "none" {
		t.Fatal(page)
	}
	checkIssueEvidenceReads(t, p, spy, []model.Issue{first, hidden})
}

func checkIssueEvidenceReads(t *testing.T, p *peopleFixture, spy *issueEvidenceSpy, issues []model.Issue) {
	t.Helper()
	first, hidden := issues[0], issues[1]
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: hidden.ID})
	got, err := execute(t.Context(), get, err)
	if err != nil || len(got.Activity) != 0 || len(spy.activityCalls) != 0 || spy.deliveryCalls != 1 {
		t.Fatal("invisible code read", got, err, spy)
	}
	get, err = p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: first.ID})
	got, err = execute(t.Context(), get, err)
	if err != nil || got.Delivery != "none" || len(spy.activityCalls) != 1 || spy.activityCalls[0].Until.Sub(spy.activityCalls[0].Since) != 6*time.Hour {
		t.Fatal(got, err, spy)
	}
	stored, err := p.state.Issue(t.Context(), first.ID)
	if err != nil || !reflect.DeepEqual(stored, first) {
		t.Fatal("issue read persisted observations", stored, err)
	}
}

func TestIssueActivityAuthorizedRunsAndWindow(t *testing.T) {
	p := people(t)
	b := batch(t)
	b.Runs[0].Prepared = landedAdmission(t, runID, b.Runs[0].Request)
	if _, err := p.state.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	v := evidenceIssue(t, p, repository)
	for _, window := range []string{"", "24h"} {
		get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: window})
		got, err := execute(t.Context(), get, err)
		if err != nil || len(got.Activity) != 1 || got.Activity[0].RunID != runID || got.Activity[0].Actor != "worker" {
			t.Fatal(got, err)
		}
	}
	for _, invalid := range []string{"0h", "-1h", "25h", "no"} {
		if _, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: invalid}); err == nil {
			t.Fatal("invalid activity accepted", invalid)
		}
	}
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID})
	if err != nil {
		t.Fatal(err)
	}
	p.f.store.Actors[caller().Fingerprint] = actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "key", Scope: []string{"private"}}
	if _, err := get(t.Context()); err == nil {
		t.Fatal("prepared read survived revoked repository scope")
	}
}

type issuePresenceFixture struct{ row model.IssueActivity }

func (p issuePresenceFixture) Online(actor.Actor, time.Time) model.AgentsOnline {
	return model.AgentsOnline{Count: 1}
}
func (p issuePresenceFixture) LastCall(_ actor.Actor, owner, _ string, _ time.Time) *model.IssueActivity {
	if owner == p.row.Actor {
		row := p.row
		return &row
	}
	return nil
}

func TestIssueLockOwnerPresenceJoinsActivityAndList(t *testing.T) {
	p := people(t)
	v := evidenceIssue(t, p, repository)
	lock, err := p.f.s.PrepareIssueLock(t.Context(), workerCaller(), apicontract.IssueLockArgs{ID: v.ID})
	if _, err := execute(t.Context(), lock, err); err != nil {
		t.Fatal(err)
	}
	presence := issuePresenceFixture{row: model.IssueActivity{Time: p.f.c.Now().Add(-time.Second), Kind: "mcp", Summary: "last call 1s ago", Actor: "worker", Status: "online", Calls: 8}}
	ctx := apicontract.WithAgentPresence(t.Context(), presence)
	get, err := p.f.s.PrepareIssueGet(ctx, workerCaller(), apicontract.IssueGetArgs{ID: v.ID})
	got, err := execute(ctx, get, err)
	if err != nil || len(got.Activity) != 1 || got.Activity[0].Calls != 8 {
		t.Fatal(got, err)
	}
	list, err := p.f.s.PrepareIssueList(ctx, workerCaller(), apicontract.IssueListArgs{})
	page, err := execute(ctx, list, err)
	if err != nil || page.Agents == nil || page.Agents.Count != 1 {
		t.Fatal(page, err)
	}
}

func TestIssueEvidenceKeepsCompleteBodyReadable(t *testing.T) {
	p := people(t)
	v := evidenceIssue(t, p, repository)
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("b", model.IssueBytes-len(raw))
	v, err = p.state.UpdateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.IssuePatch{ID: v.ID, Body: &body})
	if err != nil {
		t.Fatal(err)
	}
	b := batch(t)
	b.Runs[0].Prepared = landedAdmission(t, runID, b.Runs[0].Request)
	if _, err := p.state.AcceptBatch(t.Context(), b); err != nil {
		t.Fatal(err)
	}
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID})
	got, err := execute(t.Context(), get, err)
	if err != nil || got.Body != body || len(got.Activity) != 1 || got.Delivery != "none" {
		t.Fatal("complete body lost", err)
	}
	many, err := p.f.s.PrepareIssueGetMany(t.Context(), workerCaller(), apicontract.IssueGetManyArgs{IDs: []int64{v.ID}})
	page, err := execute(t.Context(), many, err)
	if err != nil || page.Issues[0].Issue == nil || page.Issues[0].Issue.Body != body {
		t.Fatal("single issue read differs", err)
	}
}

func TestIssueGetManyBatchesDeliveryAndOmitsActivity(t *testing.T) {
	p := people(t)
	spy := &issueEvidenceSpy{IssueStore: p.state}
	p.f.c.People.Issues = spy
	p.f.restart(t)
	a, b := evidenceIssue(t, p, repository), evidenceIssue(t, p, repository)
	call, err := p.f.s.PrepareIssueGetMany(t.Context(), workerCaller(), apicontract.IssueGetManyArgs{IDs: []int64{b.ID, 9999, a.ID, b.ID}})
	got, err := execute(t.Context(), call, err)
	if err != nil || spy.deliveryCalls != 1 || len(spy.branches) != 2 || len(spy.activityCalls) != 0 {
		t.Fatal(got, err, spy)
	}
	if len(got.Issues) != 4 || got.Issues[1].Error == nil {
		t.Fatal(got)
	}
	for _, i := range []int{0, 2, 3} {
		if got.Issues[i].Issue == nil || got.Issues[i].Issue.Delivery != "none" || len(got.Issues[i].Issue.Activity) != 0 {
			t.Fatal(got)
		}
	}
}

type unavailableDeliveryStore struct {
	service.IssueStore
	calls   int
	timeout bool
}

func (s *unavailableDeliveryStore) IssueDeliveries(ctx context.Context, b []stateport.IssueBranch) (map[stateport.IssueBranch]string, error) {
	s.calls++
	if s.calls == 1 {
		out := map[stateport.IssueBranch]string{}
		for _, v := range b {
			out[v] = "released"
		}
		return out, nil
	}
	if s.timeout {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, errors.New("delivery unavailable")
}

func TestIssueListDeliveryFailureReturnsCompletePage(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(fmt.Sprint(timeout), func(t *testing.T) {
			p := people(t)
			store := &unavailableDeliveryStore{IssueStore: p.state, timeout: timeout}
			p.f.c.People.Issues = store
			p.f.restart(t)
			for range 205 {
				evidenceIssue(t, p, repository)
			}
			start := time.Now() //nolint:forbidigo // Measure the real delivery latency regression.
			call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{Limit: 20})
			page, err := execute(t.Context(), call, err)
			elapsed := time.Since(start) //nolint:forbidigo // The performance bound is wall-clock time.
			if err != nil || len(page.Issues) != 20 || page.Total != 205 || page.Counts != (model.IssueCounts{Open: 205, Todo: 205}) || page.Finished.Count != 0 {
				t.Fatal(page, err)
			}
			raw, err := json.Marshal(page)
			if err != nil || strings.Contains(string(raw), `"delivery"`) {
				t.Fatal("partial or false delivery leaked", string(raw), err)
			}
			if elapsed >= 500*time.Millisecond {
				t.Fatal("optional evidence blocked page", elapsed)
			}
		})
	}
}
