package installer

import (
	"context"
	"errors"
	"testing"
)

func TestInstallerReleasedOperationGuidance(t *testing.T) {
	for _, tc := range []struct{ code, reason, remedy string }{
		{"cluster", "The cluster request failed.", "Check the selected context, login and permissions, then retry."},
		{"chart", "The chart operation failed.", "Correct the reported values or permissions, then rerun oberth install."},
		{"backup", "The encrypted database backup could not be completed.", "Check the age key, archive, destination and reported cause; retry with complete input."},
		{"upgrade-failed", "Upgrade did not finish or pass readiness verification.", "When oberth system status is ready, run oberth upgrade again, or run oberth rollback --yes to return."},
		{"upgrade-schema-failed", "Upgrade did not finish or pass readiness verification.", "When oberth system status is ready, run oberth upgrade again; recovery of a stopped server is manual."},
		{"terminal", "Installation needs explicit noninteractive approval.", "Review --dry-run, then rerun with --yes."},
		{"context-missing", "The selected context is not in kubeconfig.", "Choose a context listed in the selected kubeconfig file."},
	} {
		for _, cause := range []error{nil, errors.New("private-SENTINEL"), context.DeadlineExceeded} {
			p := NewProblem(tc.code, cause, "Operation: own-profile")
			if p.Reason != tc.reason || p.Remedy != tc.remedy || p.Detail != "Operation: own-profile" {
				t.Errorf("%s: released guidance changed: %s", tc.code, p)
			}
		}
	}
}
