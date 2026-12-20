package contracttest

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

type issueLifecyclePort interface {
	ScopedIssue(context.Context, stateport.IssueScope, int64) (model.Issue, error)
	CreateIssue(context.Context, stateport.Action, model.Issue) (model.Issue, error)
	UpdateIssue(context.Context, stateport.Action, model.IssuePatch) (model.Issue, error)
	CloseIssue(context.Context, stateport.Action, stateport.IssueClose) error
	ReopenIssue(context.Context, stateport.Action, stateport.IssueClose) error
	ChangeIssueLock(context.Context, stateport.Action, stateport.IssueLockRequest) error
}

// ExportedIssueLifecycle exercises the same maximal export against both owner stores.
func ExportedIssueLifecycle(t *testing.T, p issueLifecyclePort, id int64) {
	t.Helper()
	a := stateport.Action{Actor: "operator", Caller: actor.Actor{Identity: "operator", Admin: true}}
	before := readLifecycleIssue(t, p, id)
	raw, _ := json.Marshal(before.Content())
	const frozenReserve = 4096 + 18 + len(`,"work_status":""`) - len(`,"priority":"medium"`)
	if len(raw) > model.IssueBytes-frozenReserve || len(raw) < model.IssueBytes-frozenReserve-5 {
		t.Fatal("maximal export has no lifecycle reserve", len(raw))
	}
	mustRun(t, p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: id, Revision: before.Revision}))
	closed := readLifecycleIssue(t, p, id)
	if closed.State != model.IssueClosed {
		t.Fatal("close lost")
	}
	mustRun(t, p.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: id, Owner: a.Actor}))
	locked := readLifecycleIssue(t, p, id)
	if locked.Lock == nil {
		t.Fatal("lock lost")
	}
	mustRun(t, p.ReopenIssue(t.Context(), a, stateport.IssueClose{ID: id, Revision: locked.Revision}))
	after := readLifecycleIssue(t, p, id)
	if after.State != model.IssueOpen || !reflect.DeepEqual(before.History, after.History) || before.Author != after.Author || before.Closer != after.Closer || !reflect.DeepEqual(before.SourceClosedAt, after.SourceClosedAt) {
		t.Fatal("lifecycle changed source evidence")
	}
	checkFullIssueLifecycle(t, p, a)
}

func readLifecycleIssue(t *testing.T, p issueLifecyclePort, id int64) model.Issue {
	t.Helper()
	v, err := p.ScopedIssue(t.Context(), stateport.IssueScope{Global: true}, id)
	mustRun(t, err)
	raw, err := json.Marshal(v.Content())
	if err != nil {
		t.Fatal("successful operation left an unreadable issue", err)
	}
	var decoded model.Issue
	mustRun(t, json.Unmarshal(raw, &decoded))
	if !reflect.DeepEqual(v.Content(), decoded) {
		t.Fatal("issue content did not round trip")
	}
	return v
}

func checkFullIssueLifecycle(t *testing.T, p issueLifecyclePort, a stateport.Action) {
	t.Helper()
	v, err := p.CreateIssue(t.Context(), a, model.Issue{Kind: model.IssueManual, Title: "full"})
	mustRun(t, err)
	v.Revision++
	raw, _ := json.Marshal(v)
	_, err = p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: v.ID, Body: new(strings.Repeat("x", model.IssueBytes-len(raw)))})
	mustRun(t, err)
	before := readLifecycleIssue(t, p, v.ID)
	raw, _ = json.Marshal(before.Content())
	if len(raw) != model.IssueBytes {
		t.Fatal("full issue fixture is not at the authored cap", len(raw))
	}
	mustRun(t, p.CloseIssue(t.Context(), a, stateport.IssueClose{ID: v.ID, Revision: before.Revision}))
	closed := readLifecycleIssue(t, p, v.ID)
	if closed.State != model.IssueClosed || closed.ClosedAt == nil || closed.Revision != before.Revision+1 {
		t.Fatal("full issue did not close")
	}
	mustRun(t, p.ReopenIssue(t.Context(), a, stateport.IssueClose{ID: v.ID, Revision: closed.Revision}))
	after := readLifecycleIssue(t, p, v.ID)
	if after.State != model.IssueOpen || after.ClosedAt != nil || after.ReopenedAt == nil || after.Revision != closed.Revision+1 {
		t.Fatal("full issue did not reopen")
	}
	preserved := after.Content()
	preserved.Revision, preserved.UpdatedAt, preserved.ReopenedAt = before.Revision, before.UpdatedAt, before.ReopenedAt
	if !reflect.DeepEqual(before.Content(), preserved) {
		t.Fatal("full issue transition changed authored content")
	}
	if model.CheckIssueBudget(after) == nil {
		t.Fatal("transition did not exceed authored cap")
	}
	checkFullIssueGrowthAndLeases(t, p, a, after)
}

func checkFullIssueGrowthAndLeases(t *testing.T, p issueLifecyclePort, a stateport.Action, before model.Issue) {
	t.Helper()
	_, err := p.UpdateIssue(t.Context(), a, model.IssuePatch{ID: before.ID, Body: new(before.Body + "x")})
	if publicerr.Classify(err).Code() != publicerr.InvalidInput {
		t.Fatal("oversized authored growth accepted", err)
	}
	if !reflect.DeepEqual(before, readLifecycleIssue(t, p, before.ID)) {
		t.Fatal("refused authored write changed the issue")
	}
	// Operational leases do not consume authored issue capacity.
	mustRun(t, p.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: before.ID, Owner: a.Actor}))
	claimed := readLifecycleIssue(t, p, before.ID)
	if claimed.Lock == nil || !reflect.DeepEqual(before.Content(), claimed.Content()) {
		t.Fatal("full issue lease changed authored content")
	}
	mustRun(t, p.ChangeIssueLock(t.Context(), a, stateport.IssueLockRequest{ID: before.ID, Owner: a.Actor, Release: true}))
	if !reflect.DeepEqual(before.Content(), readLifecycleIssue(t, p, before.ID).Content()) {
		t.Fatal("full issue release changed authored content")
	}
}
