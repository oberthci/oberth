package stateport

import (
	"strings"
	"testing"
)

func TestHoldRefusalTextBounds(t *testing.T) {
	for _, v := range []struct {
		reason, step       string
		valid, reasonValid bool
	}{
		{strings.Repeat("é", 40), strings.Repeat("é", 200), true, true},
		{strings.Repeat("a", 41), "build", false, false},
		{"stale hold", strings.Repeat("a", 201), false, true},
		{"stale\thold", "build", false, false},
		{"stale\u0085hold", "build", false, false},
		{"stale hold", "build\x00", false, true},
		{"stale hold", "build\u009f", false, true},
		{"", "build", false, false},
		{"stale hold", "", true, true},
	} {
		q := HoldRefusal{RunID: "run", Reason: v.reason, Step: v.step}
		if q.Valid() != v.valid {
			t.Fatalf("%q %q: want valid %v", v.reason, v.step, v.valid)
		}
		action := HoldAction{RefusalReason: v.reason, Cycle: &AssistCycleChange{Operation: "resume_refused"}}
		if v.reason != "" && action.validRefusal() != v.reasonValid {
			t.Fatalf("action accepted bad reason %q", v.reason)
		}
	}
}

func TestReportedHoldRefusalKeepsNativePath(t *testing.T) {
	q := HoldRefusal{RunID: "run", Step: strings.Repeat("stage.", 40) + "build", Reason: "secret step follows", NodeID: "node", PodUID: "pod", NativeUID: "workflow", Generation: 1}
	if q.Valid() {
		t.Fatal("request step limit changed")
	}
	q.Reported = true
	if !q.Valid() || q.Audit().Step != q.Step {
		t.Fatal("native report lost its admitted path")
	}
	q.Step += "\x00"
	if q.Valid() {
		t.Fatal("native report accepted a control character")
	}
}
