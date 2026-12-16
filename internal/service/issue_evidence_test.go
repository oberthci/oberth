package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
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
	activityCalls []stateport.IssueActivityQuery
	deliveryCalls [][]int64
}

func (s *issueEvidenceSpy) IssueDelivery(ctx context.Context, scope stateport.IssueScope, ids []int64) (map[int64]string, error) {
	s.deliveryCalls = append(s.deliveryCalls, ids)
	return s.IssueStore.IssueDelivery(ctx, scope, ids)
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
	// Code outside the issue's upstream is never stored, so a visible issue
	// cannot carry code its reader may not touch.
	_, err := p.f.c.People.Issues.CreateIssue(t.Context(), stateport.Action{Actor: "worker"}, model.Issue{Title: "Branch work", Kind: model.IssueManual, Upstream: "origin", Repo: "private/team/repo", Branch: "topic"})
	if err == nil || !strings.Contains(err.Error(), "repo is outside the issue upstream") {
		t.Fatal(err)
	}
	hidden := createTask(t, p, "origin", "no code")
	call, err := p.f.s.PrepareIssueList(t.Context(), workerCaller(), apicontract.IssueListArgs{})
	page, err := execute(t.Context(), call, err)
	if err != nil {
		t.Fatal(err)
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
	if err != nil || len(got.Activity) != 0 || len(spy.activityCalls) != 0 {
		t.Fatal("issue without code read evidence", got, err, spy)
	}
	get, err = p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: first.ID, Activity: "6h"})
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
	for _, window := range []string{"6h", "24h"} {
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
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: "6h"})
	if err != nil {
		t.Fatal(err)
	}
	p.f.store.Actors[caller().Fingerprint] = actor.Actor{Identity: "worker", AuthMethod: "key", Fingerprint: "key", Scope: []string{"private"}}
	if _, err := get(t.Context()); err == nil {
		t.Fatal("prepared read survived revoked repository scope")
	}
}

type issuePresenceFixture struct{ row model.IssueActivity }

func (p issuePresenceFixture) LiveAgents(actor.Actor, time.Time) map[string]string {
	return map[string]string{(model.IssueSession{Owner: "worker", Agent: "worker"}).Key(): "other"}
}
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
	get, err := p.f.s.PrepareIssueGet(ctx, workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: "6h"})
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
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: "6h"})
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

func TestIssueGetManyIncludesDeliveryAndOmitsActivity(t *testing.T) {
	p := people(t)
	spy := &issueEvidenceSpy{IssueStore: p.state}
	p.f.c.People.Issues = spy
	p.f.restart(t)
	a, b := evidenceIssue(t, p, repository), evidenceIssue(t, p, repository)
	call, err := p.f.s.PrepareIssueGetMany(t.Context(), workerCaller(), apicontract.IssueGetManyArgs{IDs: []int64{b.ID, 9999, a.ID, b.ID}})
	got, err := execute(t.Context(), call, err)
	if err != nil || len(spy.activityCalls) != 0 {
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
	// One evidence read serves the whole call.
	if len(spy.deliveryCalls) != 1 || !slices.Equal(spy.deliveryCalls[0], []int64{b.ID, a.ID, b.ID}) {
		t.Fatal(spy.deliveryCalls)
	}
}

func TestIssueDeliveryIsReadOnlyWhereTheReplyCarriesIt(t *testing.T) {
	p := people(t)
	spy := &issueEvidenceSpy{IssueStore: p.state}
	p.f.c.People.Issues = spy
	p.f.restart(t)
	v := evidenceIssue(t, p, repository)
	update, err := p.f.s.PrepareIssueUpdate(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Title: new("renamed")})
	if _, err = execute(t.Context(), update, err); err != nil || len(spy.deliveryCalls) != 0 {
		t.Fatal("an edit observed delivery", err, spy.deliveryCalls)
	}
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID})
	if one, err := execute(t.Context(), get, err); err != nil || one.Delivery != "none" || len(spy.deliveryCalls) != 1 {
		t.Fatal("issue_get did not observe delivery once", err, spy.deliveryCalls)
	}
}

type unavailableActivityStore struct {
	service.IssueStore
	calls int
}

func (s *unavailableActivityStore) IssueActivity(context.Context, stateport.IssueActivityQuery) ([]model.IssueActivity, error) {
	s.calls++
	return nil, errors.New("activity unavailable")
}
func TestIssueActivityFailureAndOmissionKeepBody(t *testing.T) {
	p := people(t)
	v := evidenceIssue(t, p, repository)
	port := &unavailableActivityStore{IssueStore: p.state}
	p.f.c.People.Issues = port
	p.f.restart(t)
	for _, activity := range []string{"", "6h"} {
		call, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: v.ID, Activity: activity})
		got, err := execute(t.Context(), call, err)
		if err != nil || got.ID != v.ID || got.Body != v.Body || len(got.Activity) != 0 {
			t.Fatal(got, err)
		}
	}
	if port.calls != 1 {
		t.Fatal("activity was not opt-in", port.calls)
	}
}

func (issuePresenceFixture) ObserveAgents(actor.Actor, time.Time, map[string]model.OnlineAgent) {}
