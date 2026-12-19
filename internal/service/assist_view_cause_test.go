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
		name, cause, want string
		record            model.HoldRecord
	}{
		{"refused then accepted", "", "", record(refused, &resumed)},
		{"refused only", "", "unsafe route after upstream retry", record(refused, nil)},
		{"accepted then refused", "", "unsafe route after upstream retry", record(resumed.Add(time.Second), &resumed)},
		{"own cause", "exec_failed", "exec_failed", record(refused, nil)},
		{"no refusal", "", "", model.HoldRecord{ResumedAt: &resumed}},
	} {
		if got := lastAnswerCause(tc.cause, tc.record); got != tc.want {
			t.Errorf("%s: cause %q; want %q", tc.name, got, tc.want)
		}
	}
}
