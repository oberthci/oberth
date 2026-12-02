package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAssistDisplayCountStepsActors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int64
		steps []string
		want  string
	}{
		{"positive", 3, []string{"build", "test"}, "assisted ×3"},
		{"root", 1, []string{""}, "assisted ×1"},
		{"exact", 9007199254740993, []string{"build"}, "assisted ×9007199254740993"},
		{"zero", 0, nil, "assisted; not evidence"},
	} {
		run := map[string]any{"id": "run", "status": "passed", "ref": "refs/heads/work",
			"display_reason": "assisted; not evidence", "assist_count": tc.count,
			"assist_steps": tc.steps, "assist_cycles": []map[string]any{
				{"sequence": 1, "step": "build", "actor": "one", "outcome": "failed"},
				{"sequence": 2, "step": "test", "actor": "two", "outcome": "passed"}}}
		for shape, value := range map[string]any{"get": run,
			"wait": map[string]any{"run": run}} {
			t.Run(tc.name+"/"+shape, func(t *testing.T) {
				assertAssistCLI(t, value, tc.want)
			})
		}
	}
}

func assertAssistCLI(t *testing.T, value any, want string) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, detail := range []bool{false, true} {
		var out bytes.Buffer
		app := application{out: &out}
		if err := app.render(data, false, commonOptions{detail: detail}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "×0") {
			t.Fatalf("assistance summary hidden (detail=%v): %s", detail, out.String())
		}
	}
}

func TestAssistAvailabilityDisplayIsShort(t *testing.T) {
	for _, tc := range []struct {
		count        int64
		requested    bool
		reason, want string
	}{
		{0, true, "run passed", "assist available (unused)"},
		{0, false, "run passed", ""},
		{1, true, "assisted; not evidence", "assisted ×1"},
		{0, true, "assisted; not evidence", ""},
		{0, true, "resumed; not evidence", ""},
	} {
		run := map[string]any{"assist_count": json.Number(fmt.Sprint(tc.count)), "assist_requested": tc.requested, "display_reason": tc.reason, "assist_steps": []any{strings.Repeat("long", 100)}}
		got := assistSummary(run)
		if got != tc.want || len([]rune(got)) > 40 {
			t.Fatal("availability/count summary differs", got, tc.want)
		}
	}
}

func TestRunListDoesNotAddAssistLines(t *testing.T) {
	for _, requested := range []bool{false, true} {
		var out bytes.Buffer
		run := map[string]any{"id": "run", "status": "passed", "ref": "refs/heads/topic", "display_reason": "run passed", "assist_requested": requested, "assist_count": json.Number("3"), "assist_note": "assist unavailable; running normally"}
		if err := renderRuns(&out, []any{run}, nil, false); err != nil {
			t.Fatal(err)
		}
		if strings.Count(strings.TrimSpace(out.String()), "\n") != 1 || strings.Contains(out.String(), "assist") {
			t.Fatal("run list added per-run assistance lines", out.String())
		}
	}
}
