package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestStatuslineUsesRunListAndPreservesOtherOutputs(t *testing.T) {
	b := fake.Bindings()
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	started := now.Add(-42 * time.Second)
	calls := 0
	b.RunList.Handler = &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Run: func(ctx context.Context) (apicontract.RunPage, error) {
		calls++
		return apicontract.RunPage{ServerTime: now, Runs: []apicontract.RunRecord{{RunSummary: stepmodel.RunSummary{
			ID: "12345678aaaaaaaaaaaaaaaaaaaaaaaa", Repo: "forge/team/project", Ref: "refs/heads/fix/example",
			Status: stepmodel.RunPassed, DisplayReason: "assisted; not evidence", CreatedAt: started, StartedAt: &started, FinishedAt: &now,
			LogicalStepCounts: stepmodel.LogicalStepCounts{Total: 2, Passed: 2, Exact: true},
		}}}}, nil
	}}
	app, out, diagnostic := fixture(t, b)
	for _, name := range []string{"statusline", "run list", "tool run_list"} {
		out.Reset()
		diagnostic.Reset()
		args := append(strings.Fields(name), "--limit", "3")
		if name == "tool run_list" {
			args = []string{"tool", "run_list", `{"limit":3}`}
		}
		if code := app.run(t.Context(), args); code != 0 {
			t.Fatal(name, code, out.String(), diagnostic.String())
		}
		assertStatuslineText(t, name, out.String())
		out.Reset()
		if code := app.run(t.Context(), append(args, "--json")); code != 0 || !json.Valid(out.Bytes()) {
			t.Fatal("JSON output changed", name, code, out.String())
		}
	}
	assertStatuslineInputs(t, b, calls)
	for _, args := range [][]string{{"help", "statusline"}, {"statusline", "--help"}} {
		out.Reset()
		if code := app.run(t.Context(), args); code != 0 || !strings.Contains(out.String(), "--limit") {
			t.Fatal("statusline help", code, out.String())
		}
	}
	out.Reset()
	if code := app.run(t.Context(), []string{"statusline", "--imaginary"}); code != 2 || calls != 6 {
		t.Fatal("invalid flag invoked server", code, calls)
	}
}

func assertStatuslineText(t *testing.T, name, text string) {
	t.Helper()
	if name == "statusline" {
		want := "Oberth\n12345678 project fix/example ✓ passed 2/2 42s 42s  assisted; not evidence\n"
		if text != want {
			t.Fatalf("statusline: %q", text)
		}
	} else if !strings.Contains(text, "ID") || strings.Contains(text, "✓") {
		t.Fatal("ordinary list output changed", name, text)
	}
}

func assertStatuslineInputs(t *testing.T, b apicontract.Bindings, calls int) {
	t.Helper()
	inputs, _, _ := b.RunList.Handler.(*fake.Handler[apicontract.RunListArgs, apicontract.RunPage]).Observed()
	for _, input := range inputs {
		if input.Limit != 3 {
			t.Fatal("limit changed", input)
		}
	}
	if calls != 6 {
		t.Fatal("each command must list once", calls)
	}
}
