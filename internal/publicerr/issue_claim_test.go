package publicerr

import (
	"math"
	"strings"
	"testing"
)

func TestIssueClaimReceiptCommandsAndBounds(t *testing.T) {
	for _, tc := range []struct{ reason, want string }{
		{"closed", "#7 closed; oberth issue reopen 7"},
		{"in review", "in review; oberth issue update 7 --work-status ''"},
		{"waiting", "waiting; oberth issue update 7 --work-status ''"},
		{"branch differs", "branch differs; oberth issue get 7"},
		{"branch merged", "branch merged; use a new fix branch; oberth issue get 7"},
		{"issue full; not claimed", "issue full; not claimed; shorten text; oberth issue get 7"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			if got := IssueClaimLine(7, tc.reason); got != tc.want {
				t.Fatal(got)
			}
			if got := IssueClaimLine(math.MaxInt64, tc.reason); len(got) > 80 || strings.ContainsAny(got, "\n\r") {
				t.Fatal("receipt is not whole within refusal bound", got)
			}
			if err := CheckMessage(tc.reason, 40); err != nil {
				t.Fatal(err)
			}
		})
	}
}
