package main

import (
	"bytes"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCPUAdvisoryRendersOnRunGet(t *testing.T) {
	var out bytes.Buffer
	run := map[string]any{"id": "run", "status": "passed", "findings": []any{map[string]any{"advisory": true, "path": "build", "reason": "CPU request exceeds typical use", "remedy": "CPU request 1000m; typical use 80m"}}}
	if err := renderRun(&out, run, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "CPU request exceeds typical use") || !strings.Contains(out.String(), "CPU request 1000m; typical use 80m") {
		t.Fatal(out.String())
	}
}

func TestCPUAdvisoryUsesWrappedWriter(t *testing.T) {
	var out bytes.Buffer
	remedy := "CPU request 1000m; typical use 80m. Lower the CPU request in YAML to typical use if appropriate."
	finding := map[string]any{"advisory": true, "path": "build", "reason": "CPU request exceeds typical use", "remedy": remedy}
	if err := renderRunFindings(&out, map[string]any{"findings": []any{finding}}); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(out.String()), "\n") {
		if len(line) > 80 {
			t.Fatal("finding bypassed wrapped writer", line)
		}
	}
	if !strings.Contains(strings.Join(strings.Fields(out.String()), " "), remedy) {
		t.Fatal("wrapped finding lost remedy", out.String())
	}
}

func TestCPUAdvisorySanitizesFindingDisplay(t *testing.T) {
	var out bytes.Buffer
	finding := map[string]any{
		"advisory": true,
		"path":     "bu\x1b7ild\x1b]0;hidden-title\a",
		"reason":   "CPU \x1b[31mrequest\x1b[0m exceeds\u202e typical\a\nuse\r",
		"remedy":   "CPU request 1000m; typical use 80m.\x1b]0;another-title\x1b\\\nLower the CPU request in YAML to typical use if appropriate.",
	}
	if err := renderRunFindings(&out, map[string]any{"findings": []any{finding}}); err != nil {
		t.Fatal(err)
	}
	got := out.String()
	if strings.ContainsAny(got, "\x1b\u202e\a\r") {
		t.Fatalf("finding retained terminal controls: %q", got)
	}
	for _, line := range strings.Split(strings.TrimSuffix(got, "\n"), "\n") {
		if utf8.RuneCountInString(line) > 80 {
			t.Fatalf("finding exceeds 80 columns: %q", line)
		}
	}
	// Only the renderer's line breaks remain; input newlines become spaces.
	want := "Warning build: CPU request exceeds typical use\n" +
		"CPU request 1000m; typical use 80m. Lower the CPU request in YAML to typical use\n" +
		"  if appropriate.\n"
	if got != want {
		t.Fatalf("sanitized finding output = %q, want %q", got, want)
	}
}
