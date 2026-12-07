package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunFailureEvidenceUsesExistingDetail(t *testing.T) {
	run := map[string]any{"id": "deadbeef", "status": "failed", "detail": "Failure evidence:\nWorkflow event: FailedCreate policy requires limits", "steps": []any{map[string]any{"name": "build", "status": "failed", "display_reason": "out of memory", "detail": "Failure evidence:\nContainer: main OOMKilled memory cgroup exceeded"}}}
	for _, detail := range []bool{false, true} {
		var out bytes.Buffer
		if err := renderRun(&out, run, detail); err != nil {
			t.Fatal(err)
		}
		text := strings.Join(strings.Fields(out.String()), " ")
		for _, evidence := range []string{"policy requires limits", "OOMKilled memory cgroup exceeded"} {
			if strings.Contains(text, evidence) != detail {
				t.Fatalf("detail=%v: %s", detail, text)
			}
		}
	}
}
