package service

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestAssistCycleCauseComesFromTheLastAnswer(t *testing.T) {
	refused := time.Date(2026, 12, 19, 1, 53, 14, 0, time.UTC)
	resumed := refused.Add(24 * time.Second)
	record := func(at time.Time, resume *time.Time) model.HoldRecord {
		return model.HoldRecord{Refusals: []model.HoldRefusal{{Reason: "unsafe route after upstream retry", At: at}}, ResumedAt: resume}
	}
	for _, tc := range []struct {
		name, outcome, cause, want string
		record                     model.HoldRecord
	}{
		{"refused then accepted", "passed", "", "", record(refused, &resumed)},
		{"refused only", "expired", "", "unsafe route after upstream retry", record(refused, nil)},
		{"accepted then refused, still open", "open", "", "unsafe route after upstream retry", record(resumed.Add(time.Second), &resumed)},
		{"accepted then refused, passed", "passed", "", "", record(resumed.Add(time.Second), &resumed)},
		{"accepted then refused, failed", "failed", "step_failed", "step_failed", record(resumed.Add(time.Second), &resumed)},
		{"accepted then refused, failed uncaused", "failed", "", "", record(resumed.Add(time.Second), &resumed)},
		{"own cause", "expired", "exec_failed", "exec_failed", record(refused, nil)},
		{"no refusal", "passed", "", "", model.HoldRecord{ResumedAt: &resumed}},
	} {
		if got := lastAnswerCause(model.AssistCycle{Outcome: tc.outcome, Cause: tc.cause}, tc.record); got != tc.want {
			t.Errorf("%s: cause %q; want %q", tc.name, got, tc.want)
		}
	}
}
