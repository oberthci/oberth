package model

import "testing"

func TestHoldResumePending(t *testing.T) {
	for _, reason := range []string{"starting", "run is still finishing", "native deadline too soon", "pipeline changed", ""} {
		h := LiveHold{HeldNotice: HeldNotice{Reason: reason}}
		want := reason == "starting" || reason == "run is still finishing"
		if h.ResumePending() != want {
			t.Fatal(reason, h.ResumePending())
		}
		h.Actionable = true
		if h.ResumePending() {
			t.Fatal("usable hold marked pending", reason)
		}
	}
}

// A hold that only waits to settle is offered as actionable without a reason;
// a refused hold keeps its fixed reason and drops the detail.
func TestHoldNoticeAvailability(t *testing.T) {
	for _, reason := range []string{"starting", "run is still finishing", HoldSecretStepReason, HoldDeadlineReason} {
		h := LiveHold{HeldNotice: HeldNotice{Reason: reason}, Detail: "detail"}
		n := h.Notice()
		blocked := reason == HoldSecretStepReason || reason == HoldDeadlineReason
		if n.Blocked() != blocked || n.Actionable == blocked || blocked && n.Reason != reason || !blocked && n.Reason != "" {
			t.Fatalf("%s notice: %+v", reason, n)
		}
	}
	if n := (LiveHold{HeldNotice: HeldNotice{Actionable: true}}).Notice(); !n.Actionable || n.Blocked() {
		t.Fatalf("actionable hold offered as blocked: %+v", n)
	}
}
