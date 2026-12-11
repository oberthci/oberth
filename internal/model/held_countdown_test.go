package model

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestLiveHoldTTLReportsRemainingSeconds(t *testing.T) {
	for _, remaining := range []int64{292000, 1792500, 10000, 1, 0} {
		h := LiveHold{HeldNotice: HeldNotice{RunID: "run", Step: "build", Generation: 1, HeldSince: time.Unix(100, 0), TTLSeconds: 1800}, RemainingMS: remaining, ClockReason: "notice window", TTLPaused: true, Actionable: true}
		raw, err := json.Marshal(h)
		if err != nil {
			t.Fatal(err)
		}
		var got LiveHold
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatal(err)
		}
		want := (remaining + 999) / 1000
		if got.TTLSeconds != want {
			t.Errorf("remaining %dms: ttl_seconds = %d, want %d", remaining, got.TTLSeconds, want)
		}
		got.TTLSeconds = h.TTLSeconds
		if !reflect.DeepEqual(got, h) {
			t.Errorf("countdown changed other public fields: %+v", got)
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
