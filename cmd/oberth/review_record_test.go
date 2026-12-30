package main

import (
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReviewRecordCLI(t *testing.T) {
	b := fake.Bindings()
	sha, id := strings.Repeat("a", 40), strings.Repeat("b", 32)
	h := &fake.Handler[apicontract.ReviewRecordArgs, stepmodel.Review]{Value: stepmodel.Review{Reviewer: "reader", Verdict: "changes"}}
	b.ReviewRecord.Handler = h
	app, out, diag := fixture(t, b)
	args := []string{"review", "record", "--repo", "origin/team/widget", "--sha", sha, "--run-id", id, "--verdict", "changes", "--text", "Please add a test", "--issue-id", "17", "-o", "json"}
	if code := app.run(t.Context(), args); code != 0 || !strings.Contains(out.String(), "reader") {
		t.Fatal(code, out.String(), diag.String())
	}
	in, _, calls := h.Observed()
	if calls != 1 || len(in) != 1 || in[0].SHA != sha || in[0].RunID != id || in[0].IssueID == nil || *in[0].IssueID != 17 || in[0].Verdict != "changes" || in[0].Text != "Please add a test" {
		t.Fatal(in, calls)
	}
}
