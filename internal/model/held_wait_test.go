package model

import "testing"

func TestHoldResumePending(t *testing.T) {
	for _, reason := range []string{"starting", "run is still finishing", "native deadline too soon", "pipeline changed", ""} {
		h := LiveHold{Reason: reason}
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
