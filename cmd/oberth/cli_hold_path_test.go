package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stateport"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestCLIHoldWaitBannerAndDefaultDeadline(t *testing.T) {
	for _, until := range []string{"", "held", "finished", "any"} {
		t.Run(until, func(t *testing.T) {
			checkCLIHoldWaitBanner(t, until)
		})
	}
	t.Run("bare wait returns at a hold", checkCLIHoldBareWaitReturnsAtHold)
}

// The banner names the deadline the CLI keeps: the declared 86400 s, renewed
// in server-capped calls of at most 600 s until the run ends or that deadline.
func checkCLIHoldWaitBanner(t *testing.T, until string) {
	t.Helper()
	b := fake.Bindings()
	var now time.Time
	var requested []int
	b.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		requested = append(requested, q.TimeoutS)
		return func(context.Context) (apicontract.WaitResult, error) {
			now = now.Add(time.Duration(q.TimeoutS) * time.Second)
			return apicontract.WaitResult{TimedOut: true, Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}}, nil
		}, nil
	})
	app, out, diag := fixture(t, b)
	start := app.config.Time()
	now = start
	app.config.Now = func() time.Time { return now }
	args := []string{"run", "wait", "deadbeef"}
	if until != "" {
		args = append(args, "--until", until)
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, diag.String())
	}
	if len(requested) != 144 || requested[0] != 600 || now.Sub(start) != 86400*time.Second {
		t.Fatalf("default wait calls=%d first=%d elapsed=%s", len(requested), requested[0], now.Sub(start))
	}
	want := "Waiting up to 86400s for run deadbeef to finish or hold (own assisted run)."
	if until != "" {
		want = "Waiting up to 86400s for run deadbeef to reach " + until + "."
	}
	if !strings.Contains(diag.String(), want) {
		t.Fatal(diag.String())
	}
	line := cliHoldNext(t, out.String(), "run wait")
	fields, err := readPrinted(t, line)
	if err != nil || fields["id"] != "deadbeef" || fields["until"] != until {
		t.Fatal(fields, err, line)
	}
}

// A bare wait ends at the first hold of the run, long before its deadline.
func checkCLIHoldBareWaitReturnsAtHold(t *testing.T) {
	b := fake.Bindings()
	var now time.Time
	calls := 0
	held := model.HeldNotice{RunID: "deadbeef", Step: "build", NodeID: "node", PodUID: "pod", Generation: 1, Actionable: true}
	b.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		calls++
		return func(context.Context) (apicontract.WaitResult, error) {
			result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}, TimedOut: true}
			if calls == 2 {
				now = now.Add(30 * time.Second)
				result.TimedOut, result.HeldNotices = false, []model.HeldNotice{held}
				return result, nil
			}
			now = now.Add(time.Duration(q.TimeoutS) * time.Second)
			return result, nil
		}, nil
	})
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: held, State: "held", PodName: "pod"}}}}
	app, out, diag := fixture(t, b)
	start := app.config.Time()
	now = start
	app.config.Now = func() time.Time { return now }
	if code := app.run(t.Context(), []string{"run", "wait", "deadbeef"}); code != 0 {
		t.Fatal(code, out.String(), diag.String())
	}
	if calls != 2 || now.Sub(start) != 630*time.Second || !strings.Contains(out.String(), "--hold-generation 1") || strings.Contains(out.String(), "Wait timed out") {
		t.Fatal(calls, now.Sub(start), out.String(), diag.String())
	}
	if !strings.Contains(diag.String(), "Waiting up to 86400s for run deadbeef to finish or hold (own assisted run).") {
		t.Fatal(diag.String())
	}
}

func TestCLIHoldExecPositionalIDAndNext(t *testing.T) {
	for _, form := range []string{"positional", "flag", "json"} {
		t.Run(form, func(t *testing.T) {
			checkCLIHoldExecForm(t, form)
		})
	}
}

func checkCLIHoldExecForm(t *testing.T, form string) {
	t.Helper()
	b := fake.Bindings()
	h := &fake.Handler[apicontract.RunHoldExecArgs, apicontract.ExecResult]{Value: apicontract.ExecResult{Stdout: "inspected", ExitCode: 0}}
	b.RunHoldExec.Handler = h
	app, out, diag := fixture(t, b)
	args := []string{"run", "hold", "exec"}
	if form == "flag" {
		args = append(args, "--id")
	}
	args = append(args, "deadbeef", "--step", "build's [0]", "--argv", `["pwd"]`)
	if form == "json" {
		args = append(args, "--json")
	}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, out.String(), diag.String())
	}
	inputs, _, _ := h.Observed()
	if len(inputs) != 1 || inputs[0].ID != "deadbeef" || inputs[0].Step != "build's [0]" {
		t.Fatal(inputs)
	}
	checkCLIHoldExecOutput(t, out.String(), form)
}

func checkCLIHoldExecOutput(t *testing.T, output, form string) {
	t.Helper()
	if form == "json" {
		if !json.Valid([]byte(output)) || strings.Contains(output, "next:") {
			t.Fatal(output)
		}
		return
	}
	line := cliHoldNext(t, output, "run patch")
	fields, err := readPrinted(t, line)
	if err != nil || fields["id"] != "deadbeef" || fields["step"] != "" {
		t.Fatal(fields, err, line)
	}
}

func TestCLIHoldLogFooterOffersInspection(t *testing.T) {
	for _, form := range [][]string{{"build"}, {"build", "--tail"}, {"build", "--pattern", "FAIL"}, nil} {
		f, _, caller := heldLogReader(t)
		app, out, diag := fixtureCaller(t, f.svc.Bindings(), caller)
		args := append([]string{"log", f.run.ID}, form...)
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(code, out.String(), diag.String())
		}
		line := cliHoldNext(t, out.String(), "run hold exec")
		fields, err := readPrinted(t, line)
		if err != nil || fields["id"] != f.run.ID || fields["step"] != f.run.Admission.Plan.Entries[0].Path || fields["argv"] != `["pwd"]` {
			t.Fatal(fields, err, line)
		}
	}
}

func TestCLIHoldExecHelpExplainsSafeEditing(t *testing.T) {
	app, out, diag := fixture(t, fake.Bindings())
	if code := app.run(t.Context(), []string{"help", "run", "hold", "exec"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	text := strings.Join(strings.Fields(out.String()), " ")
	for _, want := range []string{"oberth run hold exec <id>", "temporary file", "mv", "run patch", "run resume", "Never replay", "secrets"} {
		if !strings.Contains(text, want) {
			t.Error("missing", want, text)
		}
	}
	for _, old := range []string{"old helpers refuse", "not secret-free", "precedes dispatch"} {
		if strings.Contains(text, old) {
			t.Error("opaque help", text)
		}
	}
}

func TestCLIHoldResumeNextWaitIgnoresEndedHold(t *testing.T) {
	f, helper := productionHoldChain(t, false, "inline")
	h := f.listAndWait(t, 1)
	out := string(f.run(t, 0, "run", "resume", f.status.run.ID, "--step", h.Step, "--pod-uid", h.PodUID, "--hold-generation", "1"))
	line := cliHoldNext(t, out, "run wait")
	if helper.reruns != 1 {
		t.Fatal("resume was not dispatched", helper.reruns)
	}
	cliHoldAwaitVerdict(t, f, h, line)
}

func cliHoldAwaitVerdict(t *testing.T, f *productionChain, h model.LiveHold, line string) {
	t.Helper()
	b := f.status.svc.Bindings()
	original := b.RunWait.Handler
	calls := 0
	b.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(ctx context.Context, c apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		calls++
		if calls != 1 {
			return nil, fmt.Errorf("wait repeated after verdict")
		}
		// Native completion can arrive before the printed wait is followed.
		if err := reportNativeHoldPass(ctx, f.status, h); err != nil {
			return nil, err
		}
		if err := cliHoldFinish(ctx, f); err != nil {
			return nil, err
		}
		return original.Prepare(ctx, c, q)
	})
	caller := f.status.caller()
	caller.CredentialID = "operator"
	app, finished, diag := fixtureCaller(t, b, caller)
	words, ok := shellWords(line)
	if !ok {
		t.Fatal(line)
	}
	code := app.run(t.Context(), words[1:])
	if code != 0 || calls != 1 || !strings.Contains(finished.String(), "resumed, passed") || strings.Contains(finished.String(), "Next hold:") {
		t.Fatal(code, calls, finished.String(), diag.String())
	}
	t.Logf("$ %s\n%s", line, finished.String())
}

func cliHoldNext(t *testing.T, out, path string) string {
	t.Helper()
	prefix := "next: oberth " + path + " "
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, prefix) {
			return strings.TrimPrefix(line, "next: ")
		}
	}
	t.Fatalf("missing %s in %s", prefix, out)
	return ""
}

func TestCLIHoldDefaultWaitStillOffersNextFailure(t *testing.T) {
	b := fake.Bindings()
	calls := 0
	b.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(_ context.Context, _ apicontract.Caller, q apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
		calls++
		result := apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}, HoldEndCursor: 42}
		if calls == 1 {
			result.HoldEnds = []model.HoldEnd{{Outcome: "resumed"}}
		} else {
			if q.HoldEndCursor != 42 {
				return nil, fmt.Errorf("lost end cursor: %d", q.HoldEndCursor)
			}
			result.HeldNotices = []model.HeldNotice{{RunID: "deadbeef", Step: "build", NodeID: "node", PodUID: "pod", Generation: 2, Actionable: true}}
		}
		return func(context.Context) (apicontract.WaitResult, error) { return result, nil }, nil
	})
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{RunID: "deadbeef", Step: "build", NodeID: "node", PodUID: "pod", Generation: 2, Actionable: true}, State: "held", PodName: "pod"}}}}
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "wait", "deadbeef"}); code != 0 || calls != 2 || !strings.Contains(out.String(), "--hold-generation 2") || strings.Contains(out.String(), "Hold ended") {
		t.Fatal(code, calls, out.String(), diag.String())
	}
}

func TestCLIHoldPatchNextReadsAllPagesBeforeResume(t *testing.T) {
	f, _ := productionHoldChain(t, false, "inline")
	h := f.listAndWait(t, 1)
	line := "oberth run patch " + f.status.run.ID + " --step " + commandWord(h.Step) + " --max-bytes 64"
	pages := 0
	for !strings.HasPrefix(line, "oberth run hold list ") {
		words, ok := shellWords(line)
		if !ok {
			t.Fatal(line)
		}
		out := string(f.run(t, 0, words[1:]...))
		pages++
		if pages > 20 {
			t.Fatal("patch paging did not end", out)
		}
		if strings.Contains(out, "next: oberth run patch ") {
			line = cliHoldNext(t, out, "run patch")
		} else {
			line = cliHoldNext(t, out, "run hold list")
		}
	}
	if pages < 2 {
		t.Fatal("patch did not exercise paging", pages)
	}
	words, _ := shellWords(line)
	out := string(f.run(t, 0, words[1:]...))
	_ = cliHoldNext(t, out, "run resume")
}

func TestCLIHoldTimeoutContinuationPreservesCursors(t *testing.T) {
	b := fake.Bindings()
	var now time.Time
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(context.Context) (apicontract.WaitResult, error) {
		now = now.Add(2 * time.Second)
		return apicontract.WaitResult{Run: &stepmodel.RunSummary{ID: "deadbeef", Status: stepmodel.RunRunning}, TimedOut: true, HoldEndCursor: 43}, nil
	}}
	app, out, diag := fixture(t, b)
	now = app.config.Time()
	app.config.Now = func() time.Time { return now }
	args := []string{"run", "wait", "deadbeef", "--until", "held", "--after-holds", `["node:pod:2"]`, "--hold-end-cursor", "40", "--timeout-s", "2"}
	if code := app.run(t.Context(), args); code != 0 {
		t.Fatal(code, out.String(), diag.String())
	}
	line := cliHoldNext(t, out.String(), "run wait")
	fields, err := readPrinted(t, line)
	words, _ := shellWords(line)
	options, _, problems := parseCommon(words[1:])
	if err != nil || len(problems) > 0 || strings.Join(options.afterHolds, ",") != "node:pod:2" || fields["hold_end_cursor"] != "43" || fields["timeout_s"] != "2" {
		t.Fatal(fields, err, line)
	}
}

func cliHoldFinish(ctx context.Context, f *productionChain) error {
	r, err := f.status.owner.c.store.Run(ctx, f.status.run.ID)
	if err != nil {
		return err
	}
	return f.status.owner.c.store.Finish(ctx, stateport.Action{}, stateport.RunUpdate{ID: r.ID, Revision: r.Revision, Status: stepmodel.RunPassed})
}
