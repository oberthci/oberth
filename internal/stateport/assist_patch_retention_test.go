package stateport

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestAssistPatchRetentionUsesFinishedTimeAndSealedResume(t *testing.T) {
	finish := time.Date(2026, 1, 1, 0, 0, 0, 123, time.UTC)
	for _, tc := range []struct {
		name   string
		status stepmodel.RunStatus
		state  string
		count  int64
		finish *time.Time
		keep   bool
	}{
		{"passed", stepmodel.RunPassed, "sealed", 1, &finish, true},
		{"failed", stepmodel.RunFailed, "sealed", 1, &finish, true},
		{"cancelled", stepmodel.RunCancelled, "sealed", 1, &finish, true},
		{"running", stepmodel.RunRunning, "sealed", 1, &finish, false},
		{"queued", stepmodel.RunQueued, "sealed", 1, &finish, false},
		{"no patch", stepmodel.RunPassed, "", 1, &finish, false},
		{"blocked", stepmodel.RunPassed, "blocked", 1, &finish, false},
		{"reserved", stepmodel.RunPassed, "sealed", 0, &finish, false},
		{"unfinished", stepmodel.RunPassed, "sealed", 1, nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Run{RunSummary: stepmodel.RunSummary{Status: tc.status, FinishedAt: tc.finish}, Assistance: model.AssistHistory{Count: tc.count, Patch: model.AssistPatch{State: tc.state}}}
			for _, at := range []struct {
				offset time.Duration
				keep   bool
			}{{24*time.Hour - time.Nanosecond, tc.keep}, {24 * time.Hour, false}, {24*time.Hour + time.Nanosecond, false}} {
				if got := r.RetainsAssistPatch(finish.Add(at.offset)); got != at.keep {
					t.Fatal(at.offset, got, at.keep)
				}
			}
		})
	}
}
