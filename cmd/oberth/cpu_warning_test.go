package main

import (
	"bytes"
	"strings"
	"testing"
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
