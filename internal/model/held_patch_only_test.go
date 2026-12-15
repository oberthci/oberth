package model

import (
	"encoding/json"
	"testing"
)

func TestLiveHoldPublishesPatchOnlyCapability(t *testing.T) {
	for _, only := range []bool{false, true} {
		raw, err := json.Marshal(LiveHold{HeldNotice: HeldNotice{PatchOnly: only}})
		if err != nil {
			t.Fatal(err)
		}
		var wire map[string]any
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatal(err)
		}
		if only && wire["patch_only"] != true || !only && wire["patch_only"] != false {
			t.Fatalf("patch-only capability %t: %s", only, raw)
		}
		var got LiveHold
		if err := json.Unmarshal(raw, &got); err != nil || got.PatchOnly != only {
			t.Fatalf("round trip lost capability: %+v %v", got, err)
		}
	}
}
