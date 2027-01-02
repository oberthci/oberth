package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCLIHintNewBranchPush(t *testing.T) {
	for _, name := range []string{"init", "check"} {
		t.Run(name, func(t *testing.T) {
			checkHintNewBranchPush(t, name)
		})
	}
}

func TestCLIHintCancellation(t *testing.T) {
	for _, err := range []error{context.Canceled, fmt.Errorf("stopped: %w", context.Canceled)} {
		app, _, diag := fixture(t, fake.Bindings())
		if code := app.failedDetail(err, true); code != 130 || diag.String() != "Stopped.\n" {
			t.Fatalf("cancel: code=%d diagnostic=%q", code, diag.String())
		}
	}
	// Public refusals can carry recovery facts after an interrupted mutation.
	app, _, diag := fixture(t, fake.Bindings())
	problem := publicerr.New(publicerr.Unavailable, "Outcome unknown.", "Read current state before retrying.", context.Canceled)
	if code := app.failed(problem); code != 130 || !strings.Contains(diag.String(), "Outcome unknown.") {
		t.Fatal(code, diag.String())
	}
}

func TestCLIHintResumeWaitAndJSON(t *testing.T) {
	for _, mode := range []string{"held", "retry"} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%t", mode, asJSON), func(t *testing.T) {
				checkHintResumeWait(t, mode, asJSON)
			})
		}
	}
}

func TestCLIHintIssueMutationReceiptAndJSON(t *testing.T) {
	for _, action := range []string{"create", "close"} {
		for _, asJSON := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/json=%t", action, asJSON), func(t *testing.T) {
				checkHintIssueReceipt(t, action, asJSON)
			})
		}
	}
}

func TestCLIHintDeliveredPromotionDoesNotRepeat(t *testing.T) {
	for _, mode := range []string{"delivered", "other commit", "json"} {
		t.Run(mode, func(t *testing.T) {
			b, sha := deliveredPromotionBindings()
			next := "oberth log tested-run"
			if mode == "other commit" {
				next = "oberth promote " + strings.Repeat("b", 40)
			}
			b.CommitWait.Handler = &fake.Handler[apicontract.WaitArgs, apicontract.WaitResult]{Value: apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "tested-run", Status: stepmodel.RunPassed, Next: nextFixture(next)}}}
			app, out, diag := fixture(t, b)
			args := []string{"promote", sha, "--repo", "origin/team/widget"}
			if mode == "json" {
				args = append(args, "--json")
			}
			if code := app.run(t.Context(), args); code != 0 {
				t.Fatal(code, diag.String())
			}
			if mode == "json" {
				var result apicontract.WaitResult
				if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Run == nil || nextStepText(result.Run.Next) != next {
					t.Fatal("JSON changed", out.String(), err)
				}
				return
			}
			requireServerNext(t, out.String(), next)
		})
	}
}

func TestCLIHintMixedFailureIsNotAnOrdinaryStop(t *testing.T) {
	app, _, diag := fixture(t, fake.Bindings())
	_ = app.failed(errors.Join(context.Canceled, errors.New("write failed")))
	if !strings.Contains(diag.String(), "Command failed.") {
		t.Fatal(diag.String())
	}
}

func checkHintNewBranchPush(t *testing.T, name string) {
	t.Helper()

	b := fake.Bindings()
	b.RunCheck.Handler = &fake.Handler[apicontract.RunCheckArgs, apicontract.RunCheckResult]{Value: apicontract.RunCheckResult{OK: true}}
	app, out, diag := fixture(t, b)
	app.directory = t.TempDir()
	app.git = func(_ context.Context, args []string) (string, error) {
		if args[0] == "remote" {
			return "oberth", nil
		}
		return app.directory, nil
	}
	args := []string{name}
	if name == "check" {
		args = append(args, "--repo", "origin/team/widget")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	if name == "init" && !strings.Contains(out.String(), "docs/examples/multi-step.yaml") {
		t.Fatalf("missing multi-step example: %q", out.String())
	}
	want := "git push oberth HEAD:refs/heads/<new-branch> -o oberth.run=1"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("missing safe push recipe: %q", out.String())
	}
	checkHintPushRecipes(t, app.directory, out.String())
}

func checkHintResumeWait(t *testing.T, mode string, asJSON bool) {
	t.Helper()

	value := apicontract.ResumeResult{Run: "12345678", Cycle: 1, Mode: mode, Detail: "Resumed selected step."}
	b := fake.Bindings()
	b.RunResume.Handler = &fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult]{Value: value}
	app, out, diag := fixture(t, b)
	args := []string{"run", "resume", "12345678", "--step", "build", "--pod-uid", "pod", "--hold-generation", "1"}
	if asJSON {
		args = append(args, "--json")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	if asJSON {
		var got apicontract.ResumeResult
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got != value {
			t.Fatal("JSON changed", got, err)
		}
		return
	}
	if !strings.Contains(out.String(), "next: oberth run wait 12345678\n") || !strings.Contains(out.String(), value.Detail) {
		t.Fatal(out.String())
	}
}

func checkHintIssueReceipt(t *testing.T, action string, asJSON bool) {
	t.Helper()

	value := apicontract.IssueResult{ID: 7, State: model.IssueOpen, Issue: &model.Issue{ID: 7, Title: "Invented task", Body: "Invented description"}}
	b := fake.Bindings()
	args := []string{"issue", action, "--title", "Invented task", "--body", "Invented description"}
	verb := "created"
	if action == "create" {
		b.IssueCreate.Handler = &fake.Handler[apicontract.IssueCreateArgs, apicontract.IssueResult]{Value: value}
	} else {
		value.State = model.IssueClosed
		b.IssueClose.Handler = &fake.Handler[apicontract.IssueCloseArgs, apicontract.IssueResult]{Value: value}
		args = []string{"issue", "close", "7", "--reason", "Resolved"}
		verb = "closed"
	}
	app, out, diag := fixture(t, b)
	if asJSON {
		args = append(args, "--json")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	if asJSON {
		var got apicontract.IssueResult
		if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.ID != 7 || got.Issue == nil || got.Issue.Title != value.Issue.Title || got.State != value.State {
			t.Fatal("JSON changed", got, err)
		}
		return
	}
	if want := fmt.Sprintf("#7 %s\n", verb); out.String() != want {
		t.Fatalf("got %q want %q", out.String(), want)
	}
}

func checkHintPushRecipes(t *testing.T, dir, text string) {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(line, "git push ") {
			continue
		}
		words := strings.Fields(strings.ReplaceAll(line, "<new-branch>", "reviewed-topic"))
		if len(words) != 6 || words[4] != "-o" {
			t.Fatal("invalid push recipe", line)
		}
		_, ref, ok := strings.Cut(words[3], ":")
		if !ok {
			t.Fatal("push recipe has no destination", line)
		}
		if _, err := runGit(t.Context(), dir, "check-ref-format", ref); err != nil {
			t.Fatal("invalid destination ref", ref, err)
		}
		options, err := gitcache.ParsePushOptions(words[5:])
		if err != nil || !options.Run {
			t.Fatal("push recipe does not request a full run", options, err)
		}
	}
}
