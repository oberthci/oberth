package service

import (
	"github.com/oberthci/oberth/internal/stepmodel"
	"testing"
)

func TestFromStepAssistKeepsOrdinaryPendingAndTerminalStates(t *testing.T) {
	for _, tc := range []struct {
		name          string
		status        stepmodel.StepStatus
		attempt       int
		active        bool
		outcome, want string
	}{
		{"ordinary pending", stepmodel.StepPending, 1, true, "open", "gave-up"},
		{"ordinary queued", stepmodel.StepQueued, 1, true, "open", "gave-up"},
		{"ended run", stepmodel.StepQueued, 2, false, "open", "gave-up"},
		{"abandoned", stepmodel.StepQueued, 2, true, "abandoned", "gave-up"},
		{"expired", stepmodel.StepQueued, 2, true, "expired", "gave-up"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := stepmodel.RunStep{Status: tc.status, AssistCount: 1, Attempts: []stepmodel.StepAttempt{{Attempt: tc.attempt}}}
			if got := stepAssistState(s, tc.outcome, tc.active); got != tc.want {
				t.Fatal(got, tc.want)
			}
		})
	}
}
