package store

import (
	"testing"
	"time"
)

// A claim ends at the first landing after the floor, on its branch or by batch attribution.
func TestFirstLandingAfterFloor(t *testing.T) {
	start := time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)
	landing := func(source float64, minutes int) deliveryLanding {
		return deliveryLanding{source: source, at: start.Add(time.Duration(minutes) * time.Minute)}
	}
	branch := deliveryDate{landings: []deliveryLanding{landing(1, 1), landing(4, 40), landing(3, 30)}}
	batch := deliveryDate{landings: []deliveryLanding{landing(2, 2), landing(5, 20)}}
	for _, test := range []struct {
		name          string
		branch, batch deliveryDate
		want          time.Time
	}{
		{"branch", branch, deliveryDate{}, start.Add(30 * time.Minute)},
		{"batch", deliveryDate{}, batch, start.Add(20 * time.Minute)},
		{"both", branch, batch, start.Add(20 * time.Minute)},
		{"none", deliveryDate{}, deliveryDate{}, time.Time{}},
	} {
		if got := firstLandingAfter(2, test.branch, test.batch); !got.Equal(test.want) {
			t.Errorf("%s: first landing %s, want %s", test.name, got, test.want)
		}
	}
}
