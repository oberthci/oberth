package main

import (
	"bytes"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestRVNextFormHeldPickupKeepsExactStep(t *testing.T) {
	id := strings.Repeat("a", 32)
	step := "build-" + strings.Repeat("b", 48)
	h := model.HeldNotice{RunID: id, Step: step, NodeID: "node", PodUID: "pod-uid", Generation: 1, SecondsAfterOpen: 600, Actionable: true, FirstCommand: stepmodel.NextCall("run_logs", map[string]any{"id": id, "step": step})}
	var out bytes.Buffer
	if err := renderHeldPickup(&out, h); err != nil {
		t.Fatal(err)
	}
	want := "next: oberth log " + id + " " + step + "\n"
	if !strings.Contains(out.String(), want) {
		t.Fatalf("held pickup dropped the exact step: %q; want %q", out.String(), want)
	}
}

func TestRVNextFormGenericPickupKeepsExactStep(t *testing.T) {
	id := strings.Repeat("a", 32)
	step := "build-" + strings.Repeat("b", 48)
	call := map[string]any{"name": "run_logs", "arguments": map[string]any{"id": id, "step": step}}
	got := cliHoldFact("first_command", map[string]any{"first_command": call})
	if want := "oberth log " + id + " " + step; got != want {
		t.Fatal("generic pickup discarded the step", got, want)
	}
}
