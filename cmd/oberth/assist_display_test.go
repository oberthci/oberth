package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestAssistDisplayCountStepsActors(t *testing.T) {
	var run map[string]any
	if err := json.Unmarshal([]byte(`{"id":"run","status":"passed","ref":"refs/heads/work","assist_count":3,"assist_steps":["build","test"],"assist_cycles":[{"sequence":1,"step":"build","actor":"one","outcome":"failed"},{"sequence":2,"step":"test","actor":"two","outcome":"passed"}],"display_reason":"assisted; not evidence"}`), &run); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := renderRun(&out, run, true); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "assisted ×3 · build, test · one, two") {
		t.Fatal("count/steps/actors hidden", out.String())
	}
	run["assist_count"] = float64(1)
	run["assist_steps"] = []any{""}
	run["assist_cycles"] = []any{map[string]any{"step": "", "actor": "one"}}
	out.Reset()
	if err := renderRun(&out, run, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "assisted ×1 · root · one") {
		t.Fatal("root step hidden", out.String())
	}
	run["assist_count"] = float64(0)
	out.Reset()
	if err := renderRun(&out, run, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "×0") || !strings.Contains(out.String(), "assisted; not evidence") {
		t.Fatal("zero count lost evidence exclusion", out.String())
	}
}
