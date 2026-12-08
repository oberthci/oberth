package stepmodel

import (
	"strings"
	"testing"
)

func TestMissingPriorityBoundsAndScope(t *testing.T) {
	for _, name := range []string{"fast", strings.Repeat("a", 253)} {
		reason, detail, ok := MissingPriority(&NativeDiagnostic{Source: "node", Cause: "missing_priority_class", ResourceName: name})
		if !ok || len(reason) > 40 || !strings.Contains(detail, name) {
			t.Fatalf("valid reference lost or unbounded: %q %q", reason, detail)
		}
	}
	for _, d := range []*NativeDiagnostic{nil, {Source: "pod", Cause: "missing_priority_class", ResourceName: "fast"}, {Source: "node", Cause: "unknown", ResourceName: "fast"}, {Source: "node", Cause: "missing_priority_class", ResourceName: strings.Repeat("a", 254)}, {Source: "node", Cause: "missing_priority_class", ResourceName: "private\nvalue=SENTINEL"}} {
		if _, _, ok := MissingPriority(d); ok {
			t.Fatal("unscoped or invalid fact disclosed", d)
		}
	}
}
