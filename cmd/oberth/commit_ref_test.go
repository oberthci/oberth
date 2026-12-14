package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestCommitWaitNoRunNamesCommit(t *testing.T) {
	b := fake.Bindings()
	sha := strings.Repeat("a", 40)
	b.CommitWait.Handler = &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{CommitSHA: sha, TimedOut: true}}
	a, out, diag := fixture(t, b)
	if code := a.run(t.Context(), []string{"commit", "wait", "--repo", "project", "--ref", "main", "--timeout-s", "1"}); code != 0 || !strings.Contains(out.String(), "No run for commit "+sha+".") {
		t.Fatal(code, out.String(), diag.String())
	}
}
