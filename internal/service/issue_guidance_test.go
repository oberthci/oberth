package service_test

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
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
