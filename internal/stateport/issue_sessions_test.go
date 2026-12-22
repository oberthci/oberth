package stateport

import (
	"testing"
	"time"
)

func TestIssueSessionIdleEndCoversActivityWindow(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, through := range []time.Time{{}, now.Add(-time.Minute), now.Add(time.Minute)} {
		v := IssueSessionRecord{Last: now, ActiveThrough: through}
		want := now.Add(time.Hour)
		if through.After(now) {
			want = through.Add(time.Hour)
		}
		if !v.IdleEnd().Equal(want) {
			t.Fatal("idle end lost saved or renewed activity", v.IdleEnd(), want)
		}
	}
}
