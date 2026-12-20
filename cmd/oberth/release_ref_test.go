package main

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestReleaseFollowupSelectsItsExactTagRun(t *testing.T) {
	b := passingRelease("main", *ptrReleaseSHA())
	b.RunCheck.Handler = &fake.Handler[apicontract.RunCheckArgs, apicontract.RunCheckResult]{Value: apicontract.RunCheckResult{OK: true, ReleaseTag: "v1.0.0", CommitSHA: ptrReleaseSHA()}}
	listed := &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: "release-run", Ref: "refs/tags/v1.0.0"}, RunCause: model.RunCause{Trigger: model.TriggerTag}}}}}
	b.RunList.Handler = listed
	waited := &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{}
	waited.Run = func(context.Context) (apicontract.WaitResult, error) {
		inputs, _, _ := waited.Observed()
		id := "release-run"
		if inputs[len(inputs)-1].Ref != "" {
			id = "older-tag-run"
		}
		return apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: id, CommitSHA: ptrReleaseSHA(), Status: stepmodel.RunPassed}}, nil
	}
	b.CommitWait.Handler = waited
	app, out, diag := fixture(t, b)
	app.git = func(_ context.Context, args []string) (string, error) {
		if args[0] == "config" {
			return "project", nil
		}
		return *ptrReleaseSHA(), nil
	}
	if code := app.run(t.Context(), []string{"release", "v1.0.0"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	if strings.Contains(out.String(), "older-tag-run") {
		t.Fatal("release reported another tag's run", out.String())
	}
	queries, _, calls := listed.Observed()
	if calls != 1 || (len(queries[0].Repo) != 1 || queries[0].Repo[0] != "project") || queries[0].Ref != "refs/tags/v1.0.0" {
		t.Fatal("release did not select its own tag", queries, calls)
	}
	waits, _, _ := waited.Observed()
	if waits[len(waits)-1].ID != "release-run" || waits[len(waits)-1].Ref != "" {
		t.Fatal("release wait was not bound to the tag's run", waits)
	}
}

func releaseRunPage(id string) apicontract.RunPage {
	return apicontract.RunPage{Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{ID: id}, RunCause: model.RunCause{Trigger: model.TriggerTag}}}}
}
