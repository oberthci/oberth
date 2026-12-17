package installer

import (
	"strings"
	"testing"
)

func TestEgressHostAddressesNormalizeBothPolicyAndLiveFacts(t *testing.T) {
	got := hostAddresses([]string{"203.0.113.11/32", "2001:db8::11/128", "203.0.113.11/32", "203.0.113.0/24"})
	if strings.Join(got, ",") != "2001:db8::11,203.0.113.11" {
		t.Fatal("host inventory is not canonical, unique and ordered", got)
	}
}

func TestEgressRemedyBoundsLongestCompleteAddresses(t *testing.T) {
	policy := "ffff:ffff:ffff:ffff:ffff:ffff:ffff:fffe"
	live := "ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff"
	for _, kind := range []string{"API", "nodes"} {
		drift := egressAddressRemedy(kind, []string{policy}, []string{live}, live)
		if len([]rune(drift.Remedy)) > 120 || strings.Contains(drift.Remedy, "\n") {
			t.Fatal("unbounded diagnostic", drift)
		}
		for _, text := range []string{policy, live, "oberth upgrade"} {
			if !strings.Contains(drift.Remedy, text) || !strings.Contains(drift.Detail, text) {
				t.Fatalf("incomplete %q: %+v", text, drift)
			}
		}
	}
}
