package main

import (
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueVerificationCLI(t *testing.T) {
	b := fake.Bindings()
	a := &fake.Handler[apicontract.IssueAppendArgs, apicontract.IssueResult]{}
	l := &fake.Handler[apicontract.IssueListArgs, apicontract.IssuePage]{}
	u := &fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]{}
	b.IssueAppend.Handler, b.IssueList.Handler, b.IssueUpdate.Handler = a, l, u
	for _, args := range [][]string{{"update", "17", "--verify-live=false"}, {"list", "--awaiting-verification"}, {"append", "17", "--verification", "confirm", "--text", "Tested live"}} {
		app, out, diag := fixture(t, b)
		if code := app.run(t.Context(), append(append([]string{"issue"}, args...), "-o", "json")); code != 0 {
			t.Fatal(code, out.String(), diag.String())
		}
	}
	edits, _, _ := u.Observed()
	lists, _, _ := l.Observed()
	notes, _, _ := a.Observed()
	if len(edits) != 1 || edits[0].VerifyLive == nil || *edits[0].VerifyLive || len(lists) != 1 || !lists[0].AwaitingVerification || len(notes) != 1 || notes[0].Verification != "confirm" || notes[0].Text != "Tested live" {
		t.Fatal(edits, lists, notes)
	}
}
