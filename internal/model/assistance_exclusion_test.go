package model

import (
	"encoding/json"
	"testing"
	"time"
	"unicode/utf8"
)

func TestAssistanceExclusionJSONAndReasonBudget(t *testing.T) {
	for _, reason := range []string{AssistanceHeld, AssistanceHoldExpired, AssistancePodReplaced, AssistanceHoldUnknown, AssistanceResumed} {
		o := RunOrigin{HoldExcluded: true, AssistanceExclusion: AssistanceExclusion{Reason: reason, Step: ""}}
		raw, err := json.Marshal(o)
		if err != nil {
			t.Fatal(err)
		}
		var fresh RunOrigin
		if err = json.Unmarshal(raw, &fresh); err != nil || fresh.AssistanceExclusion != o.AssistanceExclusion || !fresh.HasAssistance() || utf8.RuneCountInString(reason) > 40 {
			t.Fatal("cause or root lost", string(raw), err)
		}
	}
}

func TestHeldExclusionDeadlineFrozenAtDecision(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	raw, err := json.Marshal(HeldNotice{Step: "build", HeldSince: at, TTLSeconds: 60})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		after  time.Duration
		reason string
	}{{59 * time.Second, AssistanceHeld}, {60 * time.Second, AssistanceHoldExpired}} {
		if got := HeldExclusion(raw, at.Add(tc.after)); got != (AssistanceExclusion{Reason: tc.reason, Step: "build"}) {
			t.Fatal(got)
		}
	}
}
