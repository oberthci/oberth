package service_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport/contracttest"
)

func TestIssueTransitionBudget(t *testing.T) {
	for _, backend := range []string{"store", "fake"} {
		for _, transition := range []string{"close", "reopen", "release"} {
			t.Run(backend+"/"+transition, func(t *testing.T) {
				p := people(t)
				if backend == "fake" {
					p.f.c.People.Issues = p.f.store.native
					p.f.restart(t)
				}
				before := fullServiceIssue(t, p, transition)
				transitionFullServiceIssue(t, p, before.ID, transition)
				after := checkServiceIssueTransition(t, p, before, transition)
				checkServiceIssueGrowthRefused(t, p, after)
			})
		}
	}
}

func fullServiceIssue(t *testing.T, p *peopleFixture, transition string) model.Issue {
	t.Helper()
	v := importRecord(42)
	v.History[0].Text = strings.Repeat("h", 120000)
	if transition != "reopen" {
		v.State, v.ClosedAt = model.IssueOpen, nil
	}
	if transition == "release" {
		v.Repo, v.Branch = repository, "refs/heads/released"
	}
	if _, err := importCall(t, p, importArgs(t, v)); err != nil {
		t.Fatal(err)
	}
	prospective := serviceIssueContent(t, p, v.ID)
	prospective.Revision++
	prospective.UpdatedAt = p.f.c.Now().UTC()
	prospective.Body = ""
	raw, err := json.Marshal(prospective)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Repeat("b", model.IssueBytes-len(raw))
	call, err := p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: v.ID, Body: &body})
	if _, err = execute(t.Context(), call, err); err != nil {
		t.Fatal(err)
	}
	before := serviceIssueContent(t, p, v.ID)
	raw, err = json.Marshal(before)
	if err != nil || len(raw) != model.IssueBytes {
		t.Fatal("fixture is not at authored cap", len(raw), err)
	}
	return before
}

func transitionFullServiceIssue(t *testing.T, p *peopleFixture, id int64, transition string) {
	t.Helper()
	const reason = "transition at authored cap"
	var err error
	switch transition {
	case "close":
		err = closeIssue(t, p, adminCaller(), apicontract.IssueCloseArgs{ID: id, Reason: reason})
	case "reopen":
		call, prepareErr := p.f.s.PrepareIssueReopen(t.Context(), adminCaller(), apicontract.IssueReopenArgs{ID: id, Reason: reason})
		_, err = execute(t.Context(), call, prepareErr)
	case "release":
		port, ok := p.f.c.People.Issues.(contracttest.MovingPort)
		if !ok {
			t.Fatal("issue owner lacks release protocol")
		}
		seedWorkspacePromotion(t, p, "released", true)
		pub, readErr := port.Publication(t.Context(), "release-pub")
		if readErr != nil || pub.Status != model.PublicationDelivered || pub.Release == nil {
			t.Fatal("release receipt not committed", readErr)
		}
	}
	if err != nil {
		t.Fatal("near-cap transition refused", err)
	}
}

func checkServiceIssueTransition(t *testing.T, p *peopleFixture, before model.Issue, transition string) model.Issue {
	t.Helper()
	after := serviceIssueContent(t, p, before.ID)
	want := before.Clone()
	want.Revision++
	want.UpdatedAt = p.f.c.Now().UTC()
	want.State, want.ClosedAt = model.IssueClosed, new(want.UpdatedAt)
	if transition == "reopen" {
		want.State, want.ClosedAt, want.ReopenedAt = model.IssueOpen, nil, new(want.UpdatedAt)
	}
	if transition == "release" {
		want = before.Clone()
	}
	if !reflect.DeepEqual(after, want) {
		t.Fatal("transition changed authored fields or lost state metadata")
	}
	if transition != "release" && model.CheckIssueBudget(after) == nil {
		t.Fatal("transition did not exceed authored cap")
	}
	return after
}

func checkServiceIssueGrowthRefused(t *testing.T, p *peopleFixture, after model.Issue) {
	t.Helper()
	call, err := p.f.s.PrepareIssueAppend(t.Context(), adminCaller(), apicontract.IssueAppendArgs{ID: after.ID, Text: "cannot grow through append"})
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.InvalidInput)
	call, err = p.f.s.PrepareIssueUpdate(t.Context(), adminCaller(), apicontract.IssueUpdateArgs{ID: after.ID, Title: new(after.Title + "x")})
	_, err = execute(t.Context(), call, err)
	requireCode(t, err, publicerr.InvalidInput)
	if got := serviceIssueContent(t, p, after.ID); !reflect.DeepEqual(got, after) {
		t.Fatal("refused authored edits changed content")
	}
}

func serviceIssueContent(t *testing.T, p *peopleFixture, id int64) model.Issue {
	t.Helper()
	v := readImportedIssue(t, p, id)
	// Delivery is a service read observation, not persisted authored content.
	v.Delivery = ""
	return v.Content()
}
