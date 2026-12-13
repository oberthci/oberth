package main

import (
	"strings"
	"testing"
)

func TestIssueWorkingColumnUsesAgent(t *testing.T) {
	var out strings.Builder
	if err := renderIssueTable(&out, []any{map[string]any{"title": "fixture task", "view": "working"}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "AGENT") || strings.Contains(out.String(), "HOLDER") {
		t.Fatal(out.String())
	}
}

func TestRunHoldHeaderDisclosesPatchOnlyForSelectedHold(t *testing.T) {
	for _, patchOnly := range []bool{false, true} {
		for _, step := range []string{"build", "other"} {
			var out strings.Builder
			run := map[string]any{"assistance_header": map[string]any{"reason": "held", "step": "build"}, "holds": []any{map[string]any{"step": step, "patch_only": patchOnly}}}
			if err := renderAssistFacts(&out, run, false); err != nil {
				t.Fatal(err)
			}
			want := "held · build"
			if patchOnly && step == "build" {
				want += " · patches only"
			}
			if out.String() != want+"\n" {
				t.Fatalf("got %q, want %q", out.String(), want)
			}
		}
	}
}
