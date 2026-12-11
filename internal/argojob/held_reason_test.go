package argojob

import "testing"

func TestHeldReasonVocabulary(t *testing.T) {
	if reasonHeld != "held for a fix" {
		t.Fatalf("held reason = %q, want held for a fix", reasonHeld)
	}
}
