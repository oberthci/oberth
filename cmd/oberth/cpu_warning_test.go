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
