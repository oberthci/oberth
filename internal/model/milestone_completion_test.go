package model

import (
	"testing"
	"time"
)

func TestMilestoneCompletionTimes(t *testing.T) {
	older := time.Date(2026, 11, 10, 12, 0, 0, 0, time.UTC)
	newer := older.Add(24 * time.Hour)
	for _, times := range [][]*time.Time{{nil, &older, &newer, &older, nil}, {&newer, &older, nil}} {
		var progress MilestoneProgress
		for _, at := range times {
			progress.ObserveClosedAt(at)
		}
		if progress.LastClosedAt == nil || !progress.LastClosedAt.Equal(newer) {
			t.Fatal("latest child closure lost", progress.LastClosedAt)
		}
		if progress.LastClosedAt == &newer {
			t.Fatal("observed time aliases the caller")
		}
	}
}
