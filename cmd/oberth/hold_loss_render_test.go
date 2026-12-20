package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestHoldLossCLIReads(t *testing.T) {
	const cause = "hold lost: out of memory"
	step := map[string]any{"name": "build", "status": "failed", "assist_state": "failed", "assist_detail": "failed · " + cause, "display_reason": "exited with code 1"}
	run := map[string]any{"assist_cycles": []any{map[string]any{"sequence": 1, "step": "build", "actor": "operator", "outcome": "failed", "cause": cause}}}
	var out bytes.Buffer
	if err := renderSteps(&out, []any{step}, false); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); !strings.Contains(text, "failed · "+cause) || !strings.Contains(text, "exited with code 1") {
		t.Fatal(text)
	}
	out.Reset()
	if err := renderAssistFacts(&out, run, true); err != nil {
		t.Fatal(err)
	}
	if text := out.String(); !strings.Contains(text, "failed · "+cause) || strings.Contains(text, "resumed") {
		t.Fatal(text)
	}
}
