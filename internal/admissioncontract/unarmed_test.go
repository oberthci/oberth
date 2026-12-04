package admissioncontract

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestUnarmedReasonIsCompleteAndBounded(t *testing.T) {
	for _, refusal := range []HoldRefusal{"", HoldNativeDeadline, "reads a secret", "uses helper namespace", "uses artifacts", "no explicit command", "not a container or script", "is a daemon", "has authored probes", "has container restart policy", "has unsupported retries", "has unsupported retry policy", "has unresolved retry limit", "retries on failure", "inside a loop", "shared with ineligible use", HoldRefusal(strings.Repeat("界", 41))} {
		entry := PlanEntry{HoldRefusal: refusal}
		reason := entry.UnarmedReason()
		if !strings.HasPrefix(reason, "not armed: ") || utf8.RuneCountInString(reason) > 40 || strings.Contains(reason, "...") {
			t.Fatal(reason)
		}
		entry.HoldArmed = true
		if entry.UnarmedReason() != "" {
			t.Fatal("armed step given refusal", entry)
		}
	}
}

func TestLongInputRefusalKeepsSpecificReason(t *testing.T) {
	entry := PlanEntry{HoldRefusal: HoldRefusal("input " + strings.Repeat("long", 30) + ": mutable volume")}
	if got := entry.UnarmedReason(); got != "not armed: input: mutable volume" {
		t.Fatal(got)
	}
}
