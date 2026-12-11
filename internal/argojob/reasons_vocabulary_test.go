package argojob

import "testing"

func TestHeldReasonVocabulary(t *testing.T) {
	if reasonHeld != "held for a fix" {
		t.Fatalf("held reason = %q; UI tabs and glossary call it %q", reasonHeld, "held for a fix")
	}
}
