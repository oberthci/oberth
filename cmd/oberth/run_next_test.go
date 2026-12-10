package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRunNextDisplayedBeforeAccountingAcrossCLIAndMCP(t *testing.T) {
	const next = "git push oberth HEAD -o oberth.resume=1 # fix first; reruns ~3/22 steps"
	run := map[string]any{"id": "12345678", "repo": "org/app", "ref": "refs/heads/topic", "status": "failed", "next": next, "assist_count": 2, "log_usage": map[string]any{"bytes": 123}}
	requireCLINext(t, run, next)
	requireMCPNext(t, run, next)
	data, _ := json.Marshal(map[string]any{"runs": []any{run}})
	text, ok := Display("run_list", data)
	if !ok || strings.Contains(text, next) || strings.Contains(text, "next:") {
		t.Fatal("advice entered list row", text)
	}
	var out bytes.Buffer
	if err := renderRuns(&out, []any{run}, nil, true); err != nil || !strings.Contains(out.String(), "next: "+next) {
		t.Fatal(out.String(), err)
	}
}

func requireCLINext(t *testing.T, run map[string]any, next string) {
	t.Helper()
	for _, detail := range []bool{false, true} {
		var out bytes.Buffer
		if err := renderRun(&out, run, detail); err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(out.String(), "\n")
		if len(lines) < 2 || lines[1] != "next: "+next || strings.Count(out.String(), "next: ") != 1 {
			t.Fatal(out.String())
		}
	}
}
func requireMCPNext(t *testing.T, run map[string]any, next string) {
	t.Helper()
	for _, tool := range []string{"run_get", "run_wait", "wait"} {
		value := any(run)
		if tool != "run_get" {
			value = map[string]any{"run": run, "timed_out": false}
		}
		data, _ := json.Marshal(value)
		text, ok := Display(tool, data)
		if !ok || strings.Count(text, "next: "+next) != 1 {
			t.Fatal(tool, text)
		}
	}
}
