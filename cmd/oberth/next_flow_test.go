package main

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/logcontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestNextLogFooterUsesServerAdvice(t *testing.T) {
	for _, kind := range []string{"failed", "held tail", "empty"} {
		t.Run(kind, func(t *testing.T) {
			next := "oberth run rerun deadbeef"
			if kind == "empty" {
				next = ""
			}
			run := stepmodel.RunSummary{ID: "deadbeef", Repo: "origin/team/widget", Ref: "refs/heads/topic", Status: stepmodel.RunFailed, Next: nextFixture(next), Steps: []stepmodel.RunStep{{Path: "build", Name: "build", Status: stepmodel.StepFailed}}}
			args := []string{"log", run.ID, "build"}
			if kind == "held tail" {
				run.Status = stepmodel.RunRunning
				run.Steps[0].Status = stepmodel.StepHeld
				args = append(args, "--tail")
			}
			b := fake.Bindings()
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: run}}
			b.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{Content: "test output\n", Meta: logcontract.Meta{NextByteOffset: 12}}}
			app, out, diagnostic := fixture(t, b)
			if code := app.run(t.Context(), args); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			requireServerNext(t, out.String(), next)
		})
	}
}

func requireServerNext(t *testing.T, output, next string) {
	t.Helper()
	if next == "" {
		if strings.Contains(output, "next:") {
			t.Fatal("client invented advice", output)
		}
		return
	}
	if strings.Count(output, "next: "+next+"\n") != 1 || strings.Contains(output, "next:\n") {
		t.Fatal("server advice replaced or wrapped", output)
	}
}

func TestNextPromotionFlowUsesServerAdvice(t *testing.T) {
	for _, kind := range []string{"passed", "failed", "empty"} {
		t.Run(kind, func(t *testing.T) {
			sha := strings.Repeat("a", 40)
			next := "oberth log evidence-run"
			status := stepmodel.RunPassed
			if kind == "failed" {
				status = stepmodel.RunFailed
			}
			if kind == "empty" {
				next = ""
			}
			b := fake.Bindings()
			b.Promote.Handler = &fake.Handler[apicontract.PromoteArgs, apicontract.PromoteResult]{Value: apicontract.PromoteResult{ID: "promotion", TestedRunID: "tested"}}
			b.PromoteStatus.Handler = &fake.Handler[apicontract.PromoteStatusArgs, apicontract.PromotionWaitResult]{Value: apicontract.PromotionWaitResult{Promotion: &model.Promotion{ID: "promotion", Status: model.PromotionPassed, ResultSHA: sha}, Publication: &model.Publication{ID: "published", Status: model.PublicationDelivered}}}
			b.CommitWait.Handler = &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "evidence-run", Status: status, Next: nextFixture(next)}}}
			app, out, diagnostic := fixture(t, b)
			app.git = func(context.Context, []string) (string, error) { return sha, nil }
			code := app.run(t.Context(), []string{"promote", sha, "--repo", "project"})
			want := 0
			if kind == "failed" {
				want = 1
			}
			if code != want {
				t.Fatal(code, diagnostic.String())
			}
			requireServerNext(t, out.String(), next)
		})
	}
}

func TestNextReleaseFlowAndGreenValidation(t *testing.T) {
	for _, next := range []string{"oberth log release-run", ""} {
		t.Run(next, func(t *testing.T) {
			dir, sha := detachedAtMain(t)
			b := passingRelease("main", sha)
			b.CommitWait.Handler = &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "release-run", Status: stepmodel.RunPassed, CommitSHA: &sha, Next: nextFixture(next)}}}
			app, out, diagnostic := fixture(t, b)
			app.directory = dir
			app.git = func(ctx context.Context, args []string) (string, error) {
				if args[0] == "push" {
					return "", nil
				}
				return runGit(ctx, dir, args...)
			}
			if code := app.run(t.Context(), []string{"release", "v1.0.0"}); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			// The preliminary green check reads the same summary silently; the
			// final run answer displays it once, without receipt-local advice.
			requireServerNext(t, out.String(), next)
		})
	}
}

func TestNextRejectedAdmissionWithoutSteps(t *testing.T) {
	for _, next := range []string{"git push oberth HEAD -o oberth.run=1 # fix and commit first", "oberth run get deadbeef --detail"} {
		t.Run(next, func(t *testing.T) {
			b := fake.Bindings()
			b.RunGet.Handler = &fake.Handler[apicontract.RunGetArgs, apicontract.RunRecord]{Value: apicontract.RunRecord{RunSummary: stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunFailed, Next: nextFixture(next), Detail: "Pipeline admission refused; fix the pipeline."}}}
			app, out, diagnostic := fixture(t, b)
			if code := app.run(t.Context(), []string{"log", "deadbeef"}); code != 0 {
				t.Fatal(code, diagnostic.String())
			}
			command := next
			if strings.Contains(next, " #") {
				command = "git push oberth HEAD -o oberth.run=1"
			}
			requireServerNext(t, out.String(), command)
			if strings.Contains(out.String(), "next: oberth log deadbeef") {
				t.Fatal("rejected run loops back to nonexistent logs", out.String())
			}
			if _, _, calls := b.RunLogs.Handler.(*fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]).Observed(); calls != 0 {
				t.Fatal("no-step refusal read native logs", calls)
			}
			out.Reset()
			if code := app.run(t.Context(), []string{"run", "get", "deadbeef", "--detail"}); code != 0 || !strings.Contains(out.String(), "Pipeline admission refused") {
				t.Fatal("refusal-detail command is not useful", code, out.String(), diagnostic.String())
			}
		})
	}
}
