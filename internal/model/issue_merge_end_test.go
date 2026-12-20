package model

import (
	"testing"
	"time"
)

func TestObserveMergeKeepsFirstEndOfWork(t *testing.T) {
	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	at := func(minutes int) time.Time { return start.Add(time.Duration(minutes) * time.Minute) }
	for _, test := range []struct {
		name          string
		ended         *time.Time
		landing, want time.Time
	}{
		{"landing during the lease", nil, at(20), at(20)},
		{"landing after the lease", nil, at(300), at(60)},
		{"landing after the session", new(at(10)), at(20), at(10)},
		{"landing before the session end", new(at(30)), at(20), at(20)},
		{"landing before the claim", nil, at(-20), start},
		{"unknown landing after the session", new(at(10)), time.Time{}, at(10)},
	} {
		lock := IssueLock{AcquiredAt: start, ExpiresAt: at(60), EndedAt: test.ended, RunLive: true, RunID: "run"}
		lock.ObserveMerge(test.landing)
		if !lock.WorkEndedAt().Equal(test.want) || !lock.Merged || lock.RunLive || lock.Live(at(5)) {
			t.Errorf("%s: %+v, want end %s", test.name, lock, test.want)
		}
	}
}
