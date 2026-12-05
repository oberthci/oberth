package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestResourceWaitRowsRemainOneLineAndWhole(t *testing.T) {
	for _, reason := range []string{"needs 3.0 CPU; 1.2 free", "needs 4 GiB memory; 2 GiB free", "not enough CPU on any node", "not enough memory on any node"} {
		var out bytes.Buffer
		steps := []any{map[string]any{"name": "build", "status": "queued", "display_reason": reason}}
		if err := renderSteps(&out, steps, false); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[1], reason) {
			t.Fatalf("wrapped or truncated reason: %q", out.String())
		}
		out.Reset()
		runs := map[string]any{"runs": []any{map[string]any{"id": "12345678", "status": "queued", "ref": "main", "display_reason": reason}}}
		if err := renderRuns(&out, runs["runs"].([]any), runs, false); err != nil {
			t.Fatal(err)
		}
		lines = strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[1], reason) {
			t.Fatalf("wrapped or truncated run reason: %q", out.String())
		}
	}
}
