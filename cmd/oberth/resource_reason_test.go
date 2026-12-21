package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestResourceWaitRowsRemainOneLineAndWhole(t *testing.T) {
	for _, reason := range []string{"not enough CPU on any node", "not enough memory on any node"} {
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
		if err := renderRuns(&out, runs["runs"].([]any), runs, commonOptions{}); err != nil {
			t.Fatal(err)
		}
		lines = strings.Split(strings.TrimSpace(out.String()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[1], reason) {
			t.Fatalf("wrapped or truncated run reason: %q", out.String())
		}
	}
}

func TestResourceWaitAdviceThroughCLIDecoder(t *testing.T) {
	for _, resource := range []waitCLIResource{
		{"not enough CPU on any node", "Lower the CPU request in YAML to typical use if appropriate."},
		{"not enough memory on any node", "Lower the memory request in YAML to typical use if appropriate."},
		{"not enough CPU on any node", "Lower the CPU and memory requests in YAML to typical use if appropriate."},
	} {
		for _, detail := range []bool{false, true} {
			for _, list := range []bool{false, true} {
				for _, advised := range []bool{false, true} {
					checkResourceWaitCLI(t, resource, waitCLIOptions{detail: detail, list: list, advised: advised})
				}
			}
		}
	}
}

type waitCLIOptions struct{ detail, list, advised bool }
type waitCLIResource struct{ reason, advisory string }

func checkResourceWaitCLI(t *testing.T, resource waitCLIResource, options waitCLIOptions) {
	t.Helper()
	advisory := ""
	if options.advised {
		advisory = resource.advisory
	}
	reason := resource.reason
	run := apicontract.RunRecord{Advisory: advisory, RunSummary: stepmodel.RunSummary{ID: "abcdef01000000000000000000000001", Status: stepmodel.RunQueued, Ref: "main", DisplayReason: reason, Detail: "Waiting 2 h 41 min for 3.9 CPU.", Steps: []stepmodel.RunStep{{Name: "build", Status: stepmodel.StepQueued, DisplayReason: reason}}}}
	var value any = run
	if options.list {
		value = apicontract.RunPage{Runs: []apicontract.RunRecord{run}}
	}
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	app := application{out: &out}
	if err := app.render(data, false, commonOptions{detail: options.detail}); err != nil {
		t.Fatal(err)
	}
	checkResourceWaitAdvice(t, out.String(), advisory, options)
	if options.list && !options.detail {
		lines := strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
		if len(lines) != 2 {
			t.Fatalf("list row wrapped: %q", out.String())
		}
		reasonColumn := strings.Index(lines[0], "REASON")
		if reasonColumn < 0 || len(lines[1]) <= reasonColumn {
			t.Fatalf("list row lost its reason column: %q", out.String())
		}
		printedReason := strings.TrimSpace(lines[1][reasonColumn:])
		if !strings.Contains(printedReason, reason) || utf8.RuneCountInString(printedReason) > 40 {
			t.Fatalf("list row wrapped or lost its short reason: %q", out.String())
		}
	}

}

func checkResourceWaitAdvice(t *testing.T, out, advisory string, options waitCLIOptions) {
	t.Helper()
	expected := 0
	if options.advised && (!options.list || options.detail) {
		expected = 1
	}
	if count := strings.Count(out, "Lower the "); count != expected {
		t.Fatalf("advice missing or duplicated: %s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, "in YAML") && len(line) > 80 {
			t.Fatal("advisory exceeds one line", line)
		}
	}
	if expected == 1 && !strings.Contains(out, advisory) {
		t.Fatal("advisory wrapped", out)
	}
	if strings.Contains(out, "Waiting 2 h 41 min") != options.detail {
		t.Fatal("detail visibility changed", out)
	}
}
