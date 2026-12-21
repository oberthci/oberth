package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func timingRenderFixture() map[string]any {
	container := "container lifetime started: unknown\ncontainer lifetime finished: unknown\ncommand started: unknown\ncommand finished: unknown\nNative container clocks are inconsistent; elapsed time is unknown."
	timing := strings.Join([]string{
		"Native timing (observation coverage may be incomplete):",
		"queued observed: unknown", "Pod created: 2026-12-10T12:00:00Z", "Pod scheduled: unknown",
		"controller node started: unknown", "controller node finished: unknown",
		"Native attempt clocks are inconsistent; elapsed time is unknown.", container, container,
		"Observation gaps remain unknown; cause intervals are observed lower bounds.",
		"Some native timing evidence was not retained within the per-run budget.",
	}, "\n")
	return map[string]any{"id": "run", "status": "failed", "ref": "topic", "detail": "run diagnostic", "failure": map[string]any{"failed_step": "first"}, "steps": []any{
		map[string]any{"name": "first", "status": "failed", "detail": "first diagnostic\n" + timing},
		map[string]any{"name": "second", "status": "passed", "detail": "second diagnostic\n" + timing},
	}}
}

func TestTrimTimingCaveatsOnlyHumanDetail(t *testing.T) {
	run := timingRenderFixture()
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	app := application{out: &out}
	if err := app.render(raw, false, commonOptions{detail: true}); err != nil {
		t.Fatal(err)
	}
	assertHumanTimingDetail(t, out.String(), 1)
	out.Reset()
	if err := app.render(raw, false, commonOptions{}); err != nil || strings.Contains(out.String(), "observation coverage") {
		t.Fatal(err, out.String())
	}
	out.Reset()
	if err := app.render(raw, false, commonOptions{json: true}); err != nil || !bytes.Equal(out.Bytes(), append(bytes.Clone(raw), '\n')) {
		t.Fatal("JSON changed", err, out.String())
	}
	out.Reset()
	if err := renderRun(&out, run, true); err != nil {
		t.Fatal(err)
	}
	after, err := json.Marshal(run)
	if err != nil || !bytes.Equal(raw, after) {
		t.Fatal("human rendering mutated machine data", err)
	}
}

func TestTrimTimingDetailScopesEachRunAndWait(t *testing.T) {
	run := timingRenderFixture()
	var out bytes.Buffer
	if err := renderRuns(&out, []any{run, run}, nil, commonOptions{detail: true}); err != nil {
		t.Fatal(err)
	}
	assertHumanTimingDetail(t, out.String(), 2)
	out.Reset()
	if err := renderWait(&out, map[string]any{"run": run, "timed_out": false}, true); err != nil {
		t.Fatal(err)
	}
	assertHumanTimingDetail(t, out.String(), 1)
}

func TestTrimTimingLeavesOtherDetailUnchanged(t *testing.T) {
	run := timingRenderFixture()
	warning := "Native attempt clocks are inconsistent; elapsed time is unknown."
	for _, value := range run["steps"].([]any) {
		value.(map[string]any)["detail"] = warning
	}
	var out bytes.Buffer
	if err := renderRun(&out, run, true); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "Native attempt clocks are inconsistent") != 2 || strings.Contains(out.String(), "attempt clocks: inconsistent") {
		t.Fatal("unrelated detail was rewritten", out.String())
	}
}

func assertHumanTimingDetail(t *testing.T, text string, runs int) {
	t.Helper()
	for _, caveat := range []string{"observation coverage may be incomplete", "Native attempt clocks are inconsistent", "Native container clocks are inconsistent", "Observation gaps remain unknown", "Some native timing evidence was not retained"} {
		if strings.Count(text, caveat) != runs {
			t.Fatalf("caveat %q should occur once per run: %s", caveat, text)
		}
	}
	assertHumanTimingFacts(t, text, runs)
}

func assertHumanTimingFacts(t *testing.T, text string, runs int) {
	t.Helper()
	for fact, count := range map[string]int{
		"run diagnostic": runs, "first diagnostic": runs, "second diagnostic": runs,
		"queued observed: unknown": 2 * runs, "Pod created: 2026-12-10T12:00:00Z": 2 * runs, "Pod scheduled: unknown": 2 * runs,
		"controller node started: unknown": 2 * runs, "controller node finished: unknown": 2 * runs,
		"container lifetime started: unknown": 4 * runs, "container lifetime finished: unknown": 4 * runs,
		"command started: unknown": 4 * runs, "command finished: unknown": 4 * runs,
		"attempt clocks: inconsistent": 2 * runs, "container clocks: inconsistent": 4 * runs,
		"observation gaps: unknown": 2 * runs, "timing evidence: omitted": 2 * runs,
	} {
		if strings.Count(text, fact) != count {
			t.Fatalf("lost scoped fact %q: %s", fact, text)
		}
	}
	if !strings.Contains(text, "oberth log run first") {
		t.Fatal("failure advice lost", text)
	}
}
