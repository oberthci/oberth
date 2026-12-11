package stateport

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"strings"
	"testing"
	"time"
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

func TestIssueLeaseRunActivity(t *testing.T) {
	at := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	later := at.Add(time.Minute)
	for _, tc := range []struct {
		name  string
		steps []stepmodel.RunStep
		want  string
		at    time.Time
	}{
		{name: "idle", at: at},
		{name: "running", steps: []stepmodel.RunStep{{Name: "test", Status: stepmodel.StepRunning, StartedAt: &later}}, want: "test", at: later},
		{name: "gate", steps: []stepmodel.RunStep{{Name: "build", Status: stepmodel.StepRunning}, {Name: "verify", Status: stepmodel.StepHeld, StartedAt: &later}}, want: "verify", at: later},
		{name: "lock", steps: []stepmodel.RunStep{{Name: "publish", Status: stepmodel.StepQueued, DisplayReason: "waiting for a lock"}}, want: "publish", at: at},
		{name: "finished", steps: []stepmodel.RunStep{{Name: "old", Status: stepmodel.StepPassed, FinishedAt: &later}}, at: later},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, seen := IssueLeaseRunActivity(tc.steps, at, IssueLeaseRunState(stepmodel.RunRunning, tc.steps, ""))
			if name != tc.want || !seen.Equal(tc.at) {
				t.Fatal(name, seen)
			}
		})
	}
}

func TestIssueLeaseRunActivityFollowsObservedState(t *testing.T) {
	at := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, reason, want string
		steps              []stepmodel.RunStep
	}{
		{name: "run-level lock wait", reason: "waiting for a lock", steps: []stepmodel.RunStep{{Name: "build", Status: stepmodel.StepRunning}}},
		{name: "lock step", reason: "waiting for a lock", want: "publish", steps: []stepmodel.RunStep{{Name: "build", Status: stepmodel.StepRunning}, {Name: "publish", Status: stepmodel.StepQueued, DisplayReason: "waiting for a lock"}}},
		{name: "held beats lock wait", reason: "waiting for a lock", want: "verify", steps: []stepmodel.RunStep{{Name: "build", Status: stepmodel.StepRunning}, {Name: "verify", Status: stepmodel.StepHeld}}},
		{name: "step lock wait", want: "publish", steps: []stepmodel.RunStep{{Name: "build", Status: stepmodel.StepRunning}, {Name: "publish", Status: stepmodel.StepQueued, DisplayReason: "waiting for a lock"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			name, _ := IssueLeaseRunActivity(tc.steps, at, IssueLeaseRunState(stepmodel.RunRunning, tc.steps, tc.reason))
			if name != tc.want {
				t.Fatalf("step must follow observed state %s: got %q want %q", IssueLeaseRunState(stepmodel.RunRunning, tc.steps, tc.reason), name, tc.want)
			}
		})
	}
}
