package model

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestLiveHoldClockNamesAndRoundTrip(t *testing.T) {
	for _, remaining := range []int64{292000, 1792500, 10000, 1, 0} {
		h := LiveHold{HeldNotice: HeldNotice{RunID: "run", Step: "build", Generation: 1, HeldSince: time.Unix(100, 0).UTC(), SecondsAfterOpen: 1800}, RemainingMS: remaining, ClockReason: "notice window", TTLPaused: true, Actionable: true}
		raw, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		var got LiveHold
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		want := (remaining + 999) / 1000
		checkLiveHoldClockNames(t, raw, h.SecondsAfterOpen, want)
		if got.SecondsAfterOpen != h.SecondsAfterOpen {
			t.Errorf("remaining %dms: seconds_after_open = %d, want %d", remaining, got.SecondsAfterOpen, h.SecondsAfterOpen)
		}
		again, err := json.Marshal(got)
		if err != nil || !bytes.Equal(raw, again) {
			t.Errorf("round trip changed public fields: %s / %s: %v", raw, again, err)
		}
		notice, err := json.Marshal(h.HeldNotice)
		if err != nil {
			t.Fatal(err)
		}
		var saved HeldNotice
		if err := json.Unmarshal(notice, &saved); err != nil || saved != h.HeldNotice {
			t.Fatal("countdown changed recorded notice", string(notice), err)
		}
	}
}

func TestLiveHoldRestartAssociationIsInternal(t *testing.T) {
	h := LiveHold{RestartCycle: 17, NativeUID: "native-only"}
	encoded, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	var got LiveHold
	if err := json.Unmarshal(encoded, &got); err != nil {
		t.Fatal(err)
	}
	if got.RestartCycle != 0 || got.NativeUID != "" {
		t.Fatal("internal association escaped onto the wire", string(encoded))
	}
	if strings.Contains(string(encoded), "native-only") || strings.Contains(string(encoded), "RestartCycle") {
		t.Fatal("internal association is public", string(encoded))
	}
}

func checkLiveHoldClockNames(t *testing.T, raw []byte, ttl, remaining int64) {
	t.Helper()
	var wire map[string]any
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if _, ok := wire["ttl_seconds"]; ok {
		t.Fatal("removed field survived", wire)
	}
	if wire["remaining_seconds"] != float64(remaining) || wire["seconds_after_open"] != float64(ttl) {
		t.Errorf("hold clock names disagree: %s", raw)
	}
}
