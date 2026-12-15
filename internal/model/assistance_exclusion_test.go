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

func TestHeldExclusionDoesNotInferOutcome(t *testing.T) {
	raw, err := json.Marshal(HeldNotice{Step: "build", HeldSince: time.Unix(1, 0), SecondsAfterOpen: 60})
	if err != nil {
		t.Fatal(err)
	}
	if got := HeldExclusion(raw); got != (AssistanceExclusion{Reason: AssistanceHeld, Step: "build"}) {
		t.Fatal("notice invented an expiry outcome", got)
	}
	if got := (AssistCycle{Step: "build", Outcome: "expired"}).Exclusion(); got.Reason != AssistanceHoldExpired {
		t.Fatal("lost recorded expiry", got)
	}
	for _, data := range []string{`{}`, `null`, `{"step":false}`} {
		if got := HeldExclusion(json.RawMessage(data)); got != (AssistanceExclusion{Reason: AssistanceHeld, Step: AssistanceUnknownStep}) {
			t.Fatal("missing historical step was called root", got)
		}
	}
}
