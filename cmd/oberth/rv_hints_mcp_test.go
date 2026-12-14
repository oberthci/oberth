package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRVHintsMCPReasonValue(t *testing.T) {
	const reason = "passed before patch; not predictive"
	for _, tool := range []string{"run_get", "run_list", "run_wait", "commit_wait"} {
		run := map[string]any{"id": "12345678", "ref": "refs/heads/topic", "status": "passed", "display_reason": reason}
		var value any = run
		if tool == "run_list" {
			value = map[string]any{"runs": []any{run}}
		}
		if tool == "run_wait" || tool == "commit_wait" {
			value = map[string]any{"run": run, "timed_out": false}
		}
		raw, _ := json.Marshal(value)
		text, ok := Display(tool, raw)
		if !ok || !strings.Contains(text, reason) || strings.Contains(text, "patch was not checked") {
			t.Errorf("%s: %s", tool, text)
		}
	}
}
