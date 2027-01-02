package main

import (
	"bytes"
	"encoding/json"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/gitcache"
	"strings"
	"testing"
)

func TestRunNextDisplayedBeforeAccountingAcrossCLIAndMCP(t *testing.T) {
	const next = "git push oberth HEAD # run_resume 12345678; ~3/22 steps"
	run := map[string]any{"id": "12345678", "repo": "org/app", "ref": "refs/heads/topic", "status": "failed", "next": nextFixture(next), "assist_count": 2, "log_usage": map[string]any{"bytes": 123}}
	requireCLINext(t, run, "git push oberth HEAD -o oberth.resume=1")
	requireMCPNext(t, run, next)
	data, _ := json.Marshal(map[string]any{"runs": []any{run}})
	text, ok := Display("run_list", data)
	if !ok || strings.Contains(text, next) || strings.Contains(text, "next:") {
		t.Fatal("advice entered list row", text)
	}
	var out bytes.Buffer
	if err := renderRuns(&out, []any{run}, nil, commonOptions{detail: true}); err != nil || !strings.Contains(out.String(), "next: git push oberth HEAD -o oberth.resume=1") {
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
	for _, tool := range []string{"run_get", "run_wait", "commit_wait", "commit_status"} {
		value := any(run)
		if tool == "run_wait" || tool == "commit_wait" {
			value = map[string]any{"run": run, "timed_out": false}
		}
		data, _ := json.Marshal(value)
		text, ok := Display(tool, data)
		if !ok || strings.Count(text, "next: "+next) != 1 {
			t.Fatal(tool, text)
		}
	}
}

func TestRunNextManualTerminalRouteUsesParkedPushAndExistingCLI(t *testing.T) {
	const id = "12345678"
	next := "git push oberth HEAD # run_resume " + id
	words := strings.Fields(strings.SplitN(next, "#", 2)[0])
	if strings.Join(words, " ") != "git push oberth HEAD" {
		t.Fatal("wrong parked push", words)
	}
	options, err := gitcache.ParsePushOptions(words[4:])
	if err != nil || options.Run {
		t.Fatal("advice needs a push extension or starts fresh CI", options, err)
	}
	b := fake.Bindings()
	h := &fake.Handler[apicontract.RunResumeArgs, apicontract.ResumeResult]{Value: apicontract.ResumeResult{Run: "successor", Mode: "retry"}}
	b.RunResume.Handler = h
	app, out, diagnostic := fixture(t, b)
	fix := strings.Repeat("a", 40)
	if code := app.run(t.Context(), []string{"run", "resume", id, fix}); code != 0 {
		t.Fatal(code, out.String(), diagnostic.String())
	}
	inputs, _, calls := h.Observed()
	if calls != 1 || len(inputs) != 1 || inputs[0].ID != id || inputs[0].Commit != fix {
		t.Fatal("terminal command lost pushed fix", inputs, calls)
	}
}

func TestSkippedScheduleAcrossCLIAndMCP(t *testing.T) {
	const reason = "Skipped by workflow"
	r := map[string]any{"id": "nightly-1", "repo": "forge/org/app", "ref": "refs/heads/main", "selected_file": ".oberth/demo-nightly.yaml", "status": "passed", "display_reason": reason, "schedule_skipped": true}
	var cli bytes.Buffer
	if err := renderRun(&cli, r, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Split(cli.String(), "\n")[0], reason) {
		t.Fatal("bare CLI pass", cli.String())
	}
	for tool, v := range map[string]any{"run_get": r, "run_list": map[string]any{"runs": []any{r}}} {
		raw, _ := json.Marshal(v)
		text, ok := Display(tool, raw)
		if !ok || !strings.Contains(text, reason) {
			t.Fatal(tool, text)
		}
	}
}
