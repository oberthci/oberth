package stateport

import "testing"

func TestAssistCycleOperator(t *testing.T) {
	for _, test := range []struct{ operation, first string }{
		{"pickup", "reader"}, {"reserve", ""}, {"exec", "reader"}, {"resume", "reader"},
		{"checkpoint", ""}, {"finish", ""}, {"observe", ""}, {"abandon", ""},
		{"abandon_ack", ""}, {"resume_refused", ""}, {"offer", ""},
	} {
		for _, current := range []string{"", "first-agent"} {
			t.Run(test.operation+"/"+current, func(t *testing.T) {
				want := test.first
				if current != "" {
					want = current
				}
				if got := (AssistCycleChange{Operation: test.operation}).Operator(current, "reader"); got != want {
					t.Fatalf("operator=%q, want %q", got, want)
				}
			})
		}
	}
}
