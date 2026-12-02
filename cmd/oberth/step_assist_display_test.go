package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunGetDisplaysStepAssistState(t *testing.T) {
	steps := []any{}
	for _, state := range []string{"picked-up", "fixed", "gave-up", ""} {
		steps = append(steps, map[string]any{"name": "build", "status": "running", "assist_state": state})
	}
	var out bytes.Buffer
	if err := renderSteps(&out, steps, false); err != nil {
		t.Fatal(err)
	}
	for _, word := range []string{"ASSIST", "picked-up", "fixed", "gave-up"} {
		if !strings.Contains(out.String(), word) {
			t.Fatal("missing assist state", out.String())
		}
	}
}
