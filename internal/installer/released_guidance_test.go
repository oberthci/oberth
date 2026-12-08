package installer

import (
	"context"
	"errors"
	"fmt"
	"testing"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
)

func TestInstallerReleasedOperationGuidance(t *testing.T) {
	for code, want := range releasedOperationGuidance() {
		for _, cause := range []error{
			nil, errors.New("private-SENTINEL"), context.DeadlineExceeded,
			apierrors.NewServiceUnavailable("private-SENTINEL"),
			apierrors.NewTooManyRequests("private-SENTINEL", 1),
			apierrors.NewTimeoutError("private-SENTINEL", 1),
			fmt.Errorf("private-SENTINEL: %w", apierrors.NewServiceUnavailable("private")),
			errors.New("client rate limiter Wait returned an error: rate: Wait(n=1) would exceed context deadline"),
			chartError("chart", apierrors.NewServiceUnavailable("private-SENTINEL")),
		} {
			p := NewProblem(code, cause, "Operation: own-profile")
			if p.Reason != want.Reason || p.Remedy != want.Remedy || p.Detail != "Operation: own-profile" {
				t.Errorf("%s: released guidance changed: %s", code, p)
			}
		}
	}
}

// Literal Reason and Remedy fields from v0.30.34 (3b0187b3).
func releasedOperationGuidance() map[string]Problem {
	return map[string]Problem{
		"cluster":               {Reason: "The cluster request failed.", Remedy: "Check the selected context, login and permissions, then retry."},
		"chart":                 {Reason: "The chart operation failed.", Remedy: "Correct the reported values or permissions, then rerun oberth install."},
		"backup":                {Reason: "The encrypted database backup could not be completed.", Remedy: "Check the age key, archive, destination and reported cause; retry with complete input."},
		"upgrade-failed":        {Reason: "Upgrade did not finish or pass readiness verification.", Remedy: "When oberth system status is ready, run oberth upgrade again, or run oberth rollback --yes to return."},
		"upgrade-schema-failed": {Reason: "Upgrade did not finish or pass readiness verification.", Remedy: "When oberth system status is ready, run oberth upgrade again; recovery of a stopped server is manual."},
		"terminal":              {Reason: "Installation needs explicit noninteractive approval.", Remedy: "Review --dry-run, then rerun with --yes."},
		"context-missing":       {Reason: "The selected context is not in kubeconfig.", Remedy: "Choose a context listed in the selected kubeconfig file."},
	}
}
