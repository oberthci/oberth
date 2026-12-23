package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func TestAssistDisplayCountStepsActors(t *testing.T) {
	for _, tc := range []struct {
		name  string
		count int64
		steps []string
		want  string
	}{
		{"positive", 3, []string{"build", "test"}, "assisted ×3"},
		{"root", 1, []string{""}, "assisted ×1"},
		{"exact", 9007199254740993, []string{"build"}, "assisted ×9007199254740993"},
		{"zero", 0, nil, "assisted; not evidence"},
	} {
		run := map[string]any{"id": "run", "status": "passed", "ref": "refs/heads/work",
			"display_reason": "assisted; not evidence", "assist_count": tc.count,
			"assist_steps": tc.steps, "assist_cycles": []map[string]any{
				{"sequence": 1, "step": "build", "actor": "one", "outcome": "failed"},
				{"sequence": 2, "step": "test", "actor": "two", "outcome": "passed"}}}
		for shape, value := range map[string]any{"get": run,
			"wait": map[string]any{"run": run}} {
			t.Run(tc.name+"/"+shape, func(t *testing.T) {
				assertAssistCLI(t, value, tc.want)
			})
		}
	}
}

func assertAssistCLI(t *testing.T, value any, want string) {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	for _, detail := range []bool{false, true} {
		var out bytes.Buffer
		app := application{out: &out}
		if err := app.render(data, false, commonOptions{detail: detail}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), want) || strings.Contains(out.String(), "×0") {
			t.Fatalf("assistance summary hidden (detail=%v): %s", detail, out.String())
		}
	}
}

func TestAssistAvailabilityDisplayIsShort(t *testing.T) {
	for _, tc := range []struct {
		count        int64
		requested    bool
		reason, want string
	}{
		{0, true, "run passed", "assist available (unused)"},
		{0, false, "run passed", ""},
		{1, true, "assisted; not evidence", "assisted ×1"},
		{0, true, "assisted; not evidence", ""},
		{0, true, "resumed; not evidence", ""},
	} {
		run := map[string]any{"assist_count": json.Number(fmt.Sprint(tc.count)), "assist_requested": tc.requested, "display_reason": tc.reason, "assist_steps": []any{strings.Repeat("long", 100)}}
		got := assistSummary(run)
		if got != tc.want || len([]rune(got)) > 40 {
			t.Fatal("availability/count summary differs", got, tc.want)
		}
	}
}

func TestRunListDoesNotAddAssistLines(t *testing.T) {
	for _, requested := range []bool{false, true} {
		var out bytes.Buffer
		run := map[string]any{"id": "run", "status": "passed", "ref": "refs/heads/topic", "display_reason": "run passed", "assist_requested": requested, "assist_count": json.Number("3"), "assist_note": "assist unavailable; running normally"}
		if err := renderRuns(&out, []any{run}, nil, commonOptions{}); err != nil {
			t.Fatal(err)
		}
		if strings.Count(strings.TrimSpace(out.String()), "\n") != 1 || strings.Contains(out.String(), "assist") {
			t.Fatal("run list added per-run assistance lines", out.String())
		}
	}
}

func TestAssistanceExclusionDecodedCLI(t *testing.T) {
	for _, reason := range []string{"held", "hold expired", "pod replaced", "hold state unknown", "resumed"} {
		for _, step := range []string{"build", ""} {
			raw, err := json.Marshal(map[string]any{"id": "run", "status": "passed", "ref": "refs/heads/topic", "display_reason": "assisted; not evidence", "assistance_exclusion": map[string]string{"reason": reason, "step": step}, "assistance_header": map[string]string{"reason": reason, "step": step}})
			if err != nil {
				t.Fatal(err)
			}
			for _, detail := range []bool{false, true} {
				var out bytes.Buffer
				app := application{out: &out}
				if err := app.render(raw, false, commonOptions{detail: detail}); err != nil {
					t.Fatal(err)
				}
				want := reason + " · " + assistStep(step)
				if !strings.Contains(out.String(), want+"\n") {
					t.Fatal("missing one-line cause and step", want, out.String())
				}
			}
		}
	}
}

func TestPodReplacedHeaderShowsEvictionOnOneLine(t *testing.T) {
	raw := []byte(`{"id":"run","status":"passed","ref":"refs/heads/topic","display_reason":"assisted; not evidence","assistance_exclusion":{"reason":"pod replaced","step":"build"},"assistance_header":{"reason":"pod replaced","step":"build","cause":"evicted: disk pressure; restarted before main started"}}`)
	for _, list := range []bool{false, true} {
		value := raw
		if list {
			value = []byte(`{"runs":[` + string(raw) + `]}`)
		}
		var out bytes.Buffer
		app := application{out: &out}
		if err := app.render(value, false, commonOptions{detail: true}); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "pod replaced · build (evicted: disk pressure; restarted before main started)\n") {
			t.Fatal("eviction cause left the replacement line", list, out.String())
		}
	}
}

func TestAssistanceExclusionSuppressesUnusedOffer(t *testing.T) {
	raw := []byte(`{"id":"run","status":"failed","ref":"refs/heads/topic","display_reason":"step failed","assist_requested":true,"assist_count":0,"assistance_header":{"reason":"held","step":"build"},"assistance_exclusion":{"reason":"held","step":"build"}}`)
	var out bytes.Buffer
	app := application{out: &out}
	if err := app.render(raw, false, commonOptions{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "unused") || !strings.Contains(out.String(), "held · build") {
		t.Fatal("held failure displayed unused availability", out.String())
	}
}

func TestUnarmedAssistanceExclusionDecodedCLI(t *testing.T) {
	raw := []byte(`{"id":"run","status":"failed","ref":"refs/heads/topic","display_reason":"step failed","assist_requested":true,"assist_count":0,"unarmed_steps":[{"step":"other","reason":"not armed: retries on failure"}],"assistance_header":{"reason":"held","step":"build"},"assistance_exclusion":{"reason":"held","step":"build"}}`)
	var out bytes.Buffer
	app := application{out: &out}
	if err := app.render(raw, false, commonOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"held · build", "other", "not armed: retries on failure"} {
		if !strings.Contains(out.String(), want) {
			t.Fatal("lost exclusion or unarmed diagnostic", want, out.String())
		}
	}
	if strings.Contains(out.String(), "unused") {
		t.Fatal("held run advertised unused assistance", out.String())
	}
}

func TestCurrentHoldHeaderWithoutRecordedExclusion(t *testing.T) {
	raw := []byte(`{"id":"run","status":"running","ref":"refs/heads/topic","display_reason":"held for a fix","assistance_header":{"reason":"held","step":"test"},"holds":[{"step":"wrong","actionable":true}]}`)
	shown, ok := Display("run_get", raw)
	if !ok || !strings.Contains(shown, "held · test\n") {
		t.Fatal("current hold before pickup lacks header", shown)
	}
}

func TestAssistanceHeaderCLIOnlyRendersServerChoice(t *testing.T) {
	for _, step := range []string{"test", ""} {
		raw, err := json.Marshal(map[string]any{"id": "run", "status": "running", "ref": "main", "display_reason": "held for a fix",
			"assistance_header":    map[string]string{"reason": "held", "step": step},
			"assistance_exclusion": map[string]string{"reason": "held", "step": "frozen"},
			"holds":                []map[string]any{{"step": "wrong", "actionable": true}}})
		if err != nil {
			t.Fatal(err)
		}
		shown, ok := Display("run_get", raw)
		if !ok || !strings.Contains(shown, "held · "+assistStep(step)+"\n") || strings.Contains(shown, "held · wrong") || strings.Contains(shown, "held · frozen") {
			t.Fatal("CLI recomputed server header", shown)
		}
	}
}
