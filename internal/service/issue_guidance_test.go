package service_test

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/service"
	"github.com/oberthci/oberth/internal/stateport"
)

type unavailableDeliveryStore struct{ service.IssueStore }

func (s unavailableDeliveryStore) IssueDelivery(ctx context.Context, scope stateport.IssueScope, ids []int64) (map[int64]string, error) {
	delivery, err := s.IssueStore.IssueDelivery(ctx, scope, ids)
	for id := range delivery {
		delivery[id] = "unknown"
	}
	return delivery, err
}

func TestIssueDeliveryRefusalsNameNextCall(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		name, branch, status, reason, next string
		incomplete                         bool
	}{
		{"branch missing", "", "merged", "Issue branch is missing.", "issue_update", false},
		{"incomplete", "topic", "merged", "Delivery evidence is incomplete.", "issue_get", true},
		{"unpublished", "topic", "released", "Release is not yet published.", "publication_list", false},
		{"read only", "topic", "merged", "Delivery is read-only.", "issue_get", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			// Evidence budgets observe logical time rather than host scheduling.
			synctest.Test(t, func(t *testing.T) {
				p := people(t)
				issue := createWorkspace(t, p, apicontract.IssueCreateArgs{Title: "work", Repo: repository, Branch: test.branch})
				if test.incomplete {
					p.f.c.People.Issues = unavailableDeliveryStore{p.state}
					p.f.restart(t)
				}
				call, err := p.f.s.Bindings().IssueUpdate.Handler.Prepare(t.Context(), workerCaller(), apicontract.IssueUpdateArgs{ID: issue.ID, WorkStatus: &test.status})
				if call != nil {
					t.Fatal("observed status became writable")
				}
				requireIssueNextCall(t, err, test.reason, test.next)
				stored, err := p.state.Issue(t.Context(), issue.ID)
				if err != nil || !reflect.DeepEqual(stored, issue) {
					t.Fatal("refusal changed issue", stored, err)
				}
			})
		})
	}
}

func requireIssueNextCall(t *testing.T, err error, reason, next string) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != reason || publicerr.CheckMessage(p.Reason(), 40) != nil || !strings.Contains(p.Detail, "Next: "+next) {
		t.Fatal("refusal lost reason or next call", err)
	}
}

func TestIssueClaimConflictNamesReadBeforeRetry(t *testing.T) {
	p := people(t)
	issue := evidenceIssue(t, p, repository)
	if err := p.state.ChangeIssueLock(t.Context(), stateport.Action{Actor: "another"}, stateport.IssueLockRequest{ID: issue.ID, Owner: "another"}); err != nil {
		t.Fatal(err)
	}
	call, err := p.f.s.Bindings().IssueLock.Handler.Prepare(t.Context(), workerCaller(), apicontract.IssueLockArgs{ID: issue.ID})
	_, err = execute(t.Context(), call, err)
	requireIssueNextCall(t, err, "held by another for 60m", "issue_get")
	if !strings.Contains(publicerr.Classify(err).Detail, "issue_lock") {
		t.Fatal(err)
	}
}

func TestIssueIncompleteDeliverySurvivesAllReads(t *testing.T) {
	p := people(t)
	visible := evidenceIssue(t, p, repository)
	hidden := createTask(t, p, "origin", "no code")
	p.f.c.People.Issues = unavailableDeliveryStore{p.state}
	p.f.restart(t)
	get, err := p.f.s.PrepareIssueGet(t.Context(), workerCaller(), apicontract.IssueGetArgs{ID: visible.ID})
	issue, err := execute(t.Context(), get, err)
	if err != nil || issue.Delivery != "unknown" {
		t.Fatal(issue, err)
	}
	many, err := p.f.s.PrepareIssueGetMany(t.Context(), workerCaller(), apicontract.IssueGetManyArgs{IDs: []int64{visible.ID, hidden.ID, 9999}})
	page, err := execute(t.Context(), many, err)
	if err != nil {
		t.Fatal(err)
	}
	if page.Issues[0].Issue.Delivery != "unknown" || page.Issues[1].Issue.Delivery != "" || page.Issues[2].Error == nil {
		t.Fatal(page)
	}
	// Empty delivery remains distinct from failed observation.
	if page.Issues[0].Issue.WorkStatus != model.IssueWorkStatus("") {
		t.Fatal(page)
	}
}
