package stateport

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
)

func TestIssueLeaseRunState(t *testing.T) {
	for _, tc := range []struct {
		status stepmodel.RunStatus
		steps  []stepmodel.RunStep
		want   string
	}{
		{stepmodel.RunQueued, nil, "queued"}, {stepmodel.RunRunning, []stepmodel.RunStep{{Status: stepmodel.StepHeld}}, "held"},
		{stepmodel.RunQueued, []stepmodel.RunStep{{DisplayReason: "waiting for a lock"}}, "lock_wait"},
		{stepmodel.RunPassed, []stepmodel.RunStep{{Status: stepmodel.StepHeld}}, "passed"},
	} {
		if got := IssueLeaseRunState(tc.status, tc.steps, ""); got != tc.want {
			t.Fatal(got, tc.want)
		}
	}
}

func TestIssueLeaseImplicitActorAndExplicitLabelValidation(t *testing.T) {
	q := IssueLockRequest{Owner: strings.Repeat("a", 40)}
	if err := q.Validate(Action{Actor: q.Owner}); err != nil {
		t.Fatal("implicit authenticated actor rejected", err)
	}
	q.Agent = strings.Repeat("a", 25)
	if err := q.Validate(Action{Actor: q.Owner}); err == nil {
		t.Fatal("oversized explicit label accepted")
	}
}

func TestIssueLeaseRunReasonSharesHeldPrecedence(t *testing.T) {
	for _, tc := range []struct {
		status stepmodel.RunStatus
		steps  []stepmodel.RunStep
		want   string
	}{
		{stepmodel.RunQueued, nil, "lock_wait"},
		{stepmodel.RunRunning, []stepmodel.RunStep{{Status: stepmodel.StepHeld}}, "held"},
		{stepmodel.RunPassed, nil, "passed"},
	} {
		if got := IssueLeaseRunState(tc.status, tc.steps, "waiting for a lock"); got != tc.want {
			t.Fatal(got, tc.want)
		}
	}
}
