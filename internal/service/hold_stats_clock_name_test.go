package service_test

import (
	"encoding/json"
	"testing"
	"time"
)

func TestHoldStatsNamesFailureTimeHeldSince(t *testing.T) {
	f, _, h := observationHoldFixture(t)
	h.OfferedAt = h.HeldSince.Add(10 * time.Minute)
	if err := f.s.ObserveHold(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	stats := selectedHoldStats(t, f)
	if len(stats.Holds) != 1 {
		t.Fatal(stats.Holds)
	}
	raw, err := json.Marshal(stats.Holds[0])
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	var failed time.Time
	if err = json.Unmarshal(fields["held_since"], &failed); err != nil || !failed.Equal(h.HeldSince) || fields["offered_at"] != nil {
		t.Fatalf("stats must name the failure time held_since: %s (%v)", raw, err)
	}
}
