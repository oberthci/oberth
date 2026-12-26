package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

func requireIssueNextCall(t *testing.T, err error, reason, next string) {
	t.Helper()
	p := publicerr.Classify(err)
	if err == nil || p.Reason() != reason || publicerr.CheckMessage(p.Reason(), 40) != nil || !strings.Contains(p.Detail, "Next: "+next) {
		t.Fatal("refusal lost reason or next call", err)
	}
}

func TestIssueClaimConflictUsesTheAgentAndHostFromTheIssueList(t *testing.T) {
	p := people(t)
	issue := evidenceIssue(t, p, repository)
	const owner = "dev-box-agy"
	q := stateport.IssueLockRequest{ID: issue.ID, Owner: owner, Agent: owner, Display: model.IssueLockDisplay{Host: "dev-box"}}
	if err := p.state.ChangeIssueLock(t.Context(), stateport.Action{Actor: owner}, q); err != nil {
		t.Fatal(err)
	}
	c := workerCaller()
	v := leaseRead(t, p, c, issue.ID)
	if v.Agent != "agy" || v.Host != "dev-box" || v.Lock == nil || v.Lock.Owner != owner {
		t.Fatal("wrong visible agent or owner", v.Agent, v.Host, v.Lock)
	}
	call, err := p.f.s.Bindings().IssueLock.Handler.Prepare(t.Context(), c, apicontract.IssueLockArgs{ID: issue.ID})
	_, err = execute(t.Context(), call, err)
	requireIssueNextCall(t, err, "held by agy@dev-box for 60m", "issue_get")
	if !strings.HasPrefix(publicerr.Classify(err).Detail, "Holder: agy@dev-box. ") {
		t.Fatal("unexpected holder", err)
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
