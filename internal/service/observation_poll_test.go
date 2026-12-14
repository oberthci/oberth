package service

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/stateport"
)

func TestObservationAdvertisesFixedPollInterval(t *testing.T) {
	start := time.Unix(0, 0)
	v := stateport.ObservationRecord{ID: "observer", Status: "working", Created: start, Expires: start.Add(24 * time.Hour)}
	for _, tc := range []struct {
		age      time.Duration
		interval int64
	}{
		{0, 1000}, {time.Second, 1000}, {3 * time.Second, 1000}, {8 * time.Second, 1000}, {23 * time.Second, 1000}, {time.Hour, 1000},
	} {
		v.Created = start.Add(-tc.age)
		task := observationTask(v)
		if task.PollIntervalMS != tc.interval {
			t.Fatalf("age %s: interval %d, want %d", tc.age, task.PollIntervalMS, tc.interval)
		}
	}
}
