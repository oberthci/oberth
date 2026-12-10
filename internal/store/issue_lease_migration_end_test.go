package store

import (
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestIssueLeaseMigrationEndsAtLaterOfStartAndExpiry(t *testing.T) {
	start := testOptions().Clock()
	for _, tc := range []struct {
		name   string
		expiry time.Time
		ended  *time.Time
		want   time.Time
	}{
		{"no expiry", time.Time{}, nil, start},
		{"expiry before start", start.Add(-time.Hour), nil, start},
		{"expiry after start", start.Add(time.Hour), nil, start.Add(time.Hour)},
		{"existing end", time.Time{}, new(start.Add(2 * time.Hour)), start.Add(2 * time.Hour)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := legacyLockStore(t, model.IssueLock{Owner: "worker", Host: "node", AcquiredAt: start, ExpiresAt: tc.expiry, EndedAt: tc.ended})
			v, err := s.Issue(t.Context(), 90)
			requireOK(t, err)
			if v.Lock != nil || v.LastWorker == nil || v.LastWorker.EndedAt == nil || !v.LastWorker.EndedAt.Equal(tc.want) {
				t.Fatal("legacy lock ended before its start or lost its recorded end", v.Lock, v.LastWorker, tc.want)
			}
		})
	}
}
