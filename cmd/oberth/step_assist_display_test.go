package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunGetDisplaysStepAssistState(t *testing.T) {
	steps := []any{}
	for _, state := range []string{"opened", "released", "expired", "cancelled", "resumed, passed", "resumed, failed", ""} {
		steps = append(steps, map[string]any{"name": "build", "status": "running", "assist_state": state})
	}
	var out bytes.Buffer
	if err := renderSteps(&out, steps, false); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"ASSIST", "opened", "released", "expired", "cancelled", "resumed, passed", "resumed, failed"} {
		if !strings.Contains(out.String(), word) {
			t.Fatal("missing assist state", out.String())
		}
	}
}

func TestRunGetHidesUnusedAssistColumn(t *testing.T) {
	var out bytes.Buffer
	steps := []any{map[string]any{"name": "build", "status": "running"}, map[string]any{"name": "test", "status": "pending", "assist_state": ""}}
	if err := renderSteps(&out, steps, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "ASSIST") || !strings.Contains(out.String(), "REASON") {
		t.Fatal("unused assist column", out.String())
	}
}
