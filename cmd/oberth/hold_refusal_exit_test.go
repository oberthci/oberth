package main

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldCommandsRefusalExit(t *testing.T) {
	for _, tool := range []string{"run_hold_exec", "run_patch"} {
		for _, format := range []string{"text", "json"} {
			t.Run(tool+"/"+format, func(t *testing.T) { checkHoldRefusalExit(t, tool, format) })
		}
	}
}

func checkHoldRefusalExit(t *testing.T, tool, format string) {
	t.Helper()

	b := fake.Bindings()
	refusal := publicerr.New(publicerr.Conflict, "Held step is unavailable.", "Read the current holds.", nil)
	b.RunHoldExec.Handler = &fake.Handler[apicontract.RunHoldExecArgs, apicontract.ExecResult]{Error: refusal}
	b.RunPatch.Handler = &fake.Handler[apicontract.RunPatchArgs, apicontract.RunPatch]{Error: refusal}
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "patch", "deadbeef"}
	if tool == "run_hold_exec" {
		args = []string{"run", "hold", "exec", "--id", "deadbeef", "--argv", `["pwd"]`, "--reason", "inspect failure"}
	}
	if format == "json" {
		args = append(args, "--json")
	}
	if code := app.run(t.Context(), args); code != 1 {
		t.Fatalf("exit=%d out=%s diagnostic=%s", code, out, diagnostic)
	}
	text := diagnostic.String()
	if format == "json" {
		text = out.String()
		if !json.Valid(out.Bytes()) {
			t.Fatal("invalid JSON", out)
		}
	}
	if !strings.Contains(text, refusal.Reason()) {
		t.Fatal("refusal missing", out, diagnostic)
	}
}

func TestHoldCommandsResultExit(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		for _, code := range []int{0, 1, 23, 120, 126} {
			t.Run("exec/"+format+"/"+strconv.Itoa(code), func(t *testing.T) { checkHoldExecExit(t, code, format) })
		}
		for _, available := range []bool{false, true} {
			t.Run("patch/"+format+"/"+strconv.FormatBool(available), func(t *testing.T) { checkPatchExit(t, available, format) })
		}
	}
}

func checkHoldExecExit(t *testing.T, code int, format string) {
	t.Helper()

	b := fake.Bindings()
	result := apicontract.ExecResult{Stdout: "inspection output", Stderr: "inspection diagnostic", ExitCode: code}
	if code != 0 {
		result.Remedy = "For /work/src outputs: cat f > f.tmp && mv f.tmp f; then rerun the generator in this hold."
	}
	b.RunHoldExec.Handler = &fake.Handler[apicontract.RunHoldExecArgs, apicontract.ExecResult]{Value: result}
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "hold", "exec", "--id", "deadbeef", "--argv", `["pwd"]`, "--reason", "inspect failure"}
	if format == "json" {
		args = append(args, "--json")
	}
	want := 0
	if code != 0 {
		want = 1
	}
	if got := app.run(t.Context(), args); got != want {
		t.Fatalf("exit=%d want=%d out=%s diagnostic=%s", got, want, out, diagnostic)
	}
	if format == "text" && result.Remedy != "" && !strings.Contains(strings.Join(strings.Fields(out.String()), " "), result.Remedy) {
		t.Fatal("exec remedy missing", out)
	}
	if format == "json" {
		raw, _ := json.Marshal(result)
		if strings.TrimSpace(out.String()) != string(raw) {
			t.Fatal("exec JSON changed", out)
		}
	}
}

func checkPatchExit(t *testing.T, available bool, format string) {
	t.Helper()

	b := fake.Bindings()
	result := apicontract.RunPatch{Available: available, Complete: false, Patch: "patch page"}
	b.RunPatch.Handler = &fake.Handler[apicontract.RunPatchArgs, apicontract.RunPatch]{Value: result}
	app, out, diagnostic := fixture(t, b)
	args := []string{"run", "patch", "deadbeef"}
	if format == "json" {
		args = append(args, "--json")
	}
	want := 1
	if available {
		want = 0
	}
	if got := app.run(t.Context(), args); got != want {
		t.Fatalf("exit=%d want=%d out=%s diagnostic=%s", got, want, out, diagnostic)
	}
	if format == "json" {
		var page struct {
			Available bool   `json:"available"`
			Complete  bool   `json:"complete"`
			PatchFile string `json:"patch_file"`
		}
		if err := json.Unmarshal(out.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		raw, err := os.ReadFile(page.PatchFile)
		if err != nil || string(raw) != result.Patch || page.Available != available || page.Complete {
			t.Fatal("patch result changed", out, err)
		}
	}
}
