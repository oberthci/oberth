package service

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestObservationAdvertisesPollBackoff(t *testing.T) {
	start := time.Unix(0, 0)
	v := stateport.ObservationRecord{ID: "observer", Status: "working", Created: start, Expires: start.Add(24 * time.Hour)}
	for _, tc := range []struct {
		age      time.Duration
		interval int64
	}{
		{0, 1000}, {time.Second, 2000}, {3 * time.Second, 5000}, {8 * time.Second, 15000}, {23 * time.Second, 30000}, {time.Hour, 30000},
	} {
		task := observationTask(v, start.Add(tc.age))
		if task.PollIntervalMS != tc.interval {
			t.Fatalf("age %s: interval %d, want %d", tc.age, task.PollIntervalMS, tc.interval)
		}
	}
}
