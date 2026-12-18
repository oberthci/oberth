package main

import (
	"context"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/assistpatch"
	"github.com/oberthci/oberth/internal/model"
)

func TestCLIHoldExecNextReadsUnchangedHeldStep(t *testing.T) {
	b := fake.Bindings()
	b.RunHoldExec.Handler = &fake.Handler[apicontract.RunHoldExecArgs, apicontract.ExecResult]{}
	b.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{Step: "build"}}}}}
	b.RunPatch.Handler = apicontract.HandlerFunc[apicontract.RunPatchArgs, apicontract.RunPatch](func(_ context.Context, _ apicontract.Caller, q apicontract.RunPatchArgs) (apicontract.Call[apicontract.RunPatch], error) {
		// Native case: TestPatchAdviceWithUnchangedHeldStep. An earlier step
		// contributed a patch; the currently inspected held step has no edits.
		if q.Step != "" {
			return nil, assistpatch.Refuse("step has no patch contribution")
		}
		return func(context.Context) (apicontract.RunPatch, error) {
			return apicontract.RunPatch{Available: true, Complete: true, Patch: "earlier fix\n"}, nil
		}, nil
	})
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), []string{"run", "hold", "exec", "deadbeef", "--step", "build", "--argv", `["pwd"]`}); code != 0 {
		t.Fatal(code, diag.String())
	}
	line := cliHoldNext(t, out.String(), "run patch")
	words, _ := shellWords(line)
	out.Reset()
	diag.Reset()
	if code := app.run(t.Context(), words[1:]); code != 0 {
		t.Fatalf("printed next command refused: %s\n%s", line, diag.String())
	}
	if !strings.Contains(out.String(), "earlier fix") {
		t.Fatal(out.String())
	}
	_ = cliHoldNext(t, out.String(), "run hold list")
}

func TestCLIHoldExecPatchSelectionAndReadFailure(t *testing.T) {
	for _, mode := range []string{"single", "multiple", "unavailable", "json", "nonzero", "refused"} {
		t.Run(mode, func(t *testing.T) { checkCLIHoldExecSelection(t, mode) })
	}
}

func checkCLIHoldExecSelection(t *testing.T, mode string) {
	t.Helper()
	b := fake.Bindings()
	exec := &fake.Handler[apicontract.RunHoldExecArgs, apicontract.ExecResult]{}
	b.RunHoldExec.Handler = exec
	list := &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: []model.LiveHold{{HeldNotice: model.HeldNotice{Step: "build's [0]"}}}}}
	b.RunHoldList.Handler = list
	if mode == "multiple" {
		list.Value.Holds = append(list.Value.Holds, model.LiveHold{HeldNotice: model.HeldNotice{Step: "other"}})
	}
	if mode == "unavailable" {
		list.Error = assistpatch.Unavailable()
	}
	want := 0
	if mode == "nonzero" {
		exec.Value.ExitCode, want = 7, 1
	}
	if mode == "refused" {
		exec.Error, want = assistpatch.Unavailable(), 1
	}
	args := []string{"run", "hold", "exec", "deadbeef", "--step", "build's [0]", "--argv", `["pwd"]`}
	if mode == "json" {
		args = append(args, "--json")
	}
	app, out, diag := fixture(t, b)
	if code := app.run(t.Context(), args); code != want {
		t.Fatal(code, out.String(), diag.String())
	}
	checkCLIHoldSelectionOutput(t, mode, list, out.String())
}

func checkCLIHoldSelectionOutput(t *testing.T, mode string, list *fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage], output string) {
	t.Helper()
	inputs, _, _ := list.Observed()
	if mode == "json" || mode == "refused" {
		if len(inputs) != 0 || strings.Contains(output, "next:") {
			t.Fatal(inputs, output)
		}
		return
	}
	if len(inputs) != 1 || inputs[0].ID != "deadbeef" {
		t.Fatal(inputs)
	}
	path := "run patch"
	if mode == "unavailable" {
		path = "run hold list"
	}
	fields, err := readPrinted(t, cliHoldNext(t, output, path))
	step := ""
	if mode == "multiple" {
		step = "build's [0]"
	}
	if err != nil || fields["id"] != "deadbeef" || fields["step"] != step {
		t.Fatal(fields, err, output)
	}
}
