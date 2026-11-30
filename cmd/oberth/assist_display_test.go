package main

import (
	"bytes"
	"encoding/json"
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
		{"positive", 3, []string{"build", "test"}, "assisted ×3 · build, test · one, two"},
		{"root", 1, []string{""}, "assisted ×1 · root · one, two"},
		{"exact", 9007199254740993, []string{"build"}, "assisted ×9007199254740993"},
		{"zero", 0, nil, "assisted; not evidence"},
	} {
		run := map[string]any{"id": "run", "status": "passed", "ref": "refs/heads/work",
			"display_reason": "assisted; not evidence", "assist_count": tc.count,
			"assist_steps": tc.steps, "assist_cycles": []map[string]any{
				{"sequence": 1, "step": "build", "actor": "one", "outcome": "failed"},
				{"sequence": 2, "step": "test", "actor": "two", "outcome": "passed"}}}
		for shape, value := range map[string]any{"get": run,
			"list": map[string]any{"runs": []any{run}}, "wait": map[string]any{"run": run}} {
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
