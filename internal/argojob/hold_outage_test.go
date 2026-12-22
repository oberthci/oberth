package argojob

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestHoldOutageLongerThanNoticeWindow(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	// A second owner is deliberately never offered by the fixture.
	o = newHoldOwner(t.Context(), o.runtime, o.config, 7)
	t.Cleanup(o.close)
	failed := clock.Now()
	clock.advance(10 * time.Minute)
	if o.expire() {
		t.Fatal("hold expired during outage before its first offer")
	}
	req := holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "readiness", Op: "offer"}
	_, frame, _, _ := o.admit(t.Context(), req)
	offered := clock.Now()
	if frame.Type != "held" || !frame.OpenBy.Equal(offered.Add(5*time.Minute)) || !frame.HeldSince.Equal(failed) {
		t.Fatal("recovery did not grant the full notice window", frame)
	}
	assertOfferedTime(t, frame, offered)
	_, status, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	assertOfferedTime(t, status, offered)
	body, err := os.ReadFile(filepath.Join(o.runtime.root, "result.json"))
	if err != nil {
		t.Fatal(err)
	}
	assertOfferedTime(t, json.RawMessage(body), offered)
	clock.advance(4 * time.Minute)
	_, frame, _, _ = o.admit(t.Context(), req)
	if !frame.OpenBy.Equal(offered.Add(5 * time.Minute)) {
		t.Fatal("another observation renewed notice", frame)
	}
	assertOfferedTime(t, frame, offered)
	clock.advance(time.Minute)
	if !o.expire() {
		t.Fatal("unopened hold outlived its first-offer window")
	}
}

func assertOfferedTime(t *testing.T, value any, want time.Time) {
	t.Helper()
	body, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		OfferedAt time.Time `json:"offered_at"`
	}
	if err := json.Unmarshal(body, &got); err != nil || !got.OfferedAt.Equal(want) {
		t.Fatalf("first offer lost: %s, want %s: %v", body, want, err)
	}
}

func TestFirstOfferKeepsNativeAndSharedCaps(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprint(native), func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			o = newHoldOwner(t.Context(), o.runtime, o.config, 7)
			t.Cleanup(o.close)
			if native {
				o.nativeDeadline = clock.Now().Add(10 * time.Minute)
			}
			clock.advance(10 * time.Minute)
			if !native {
				clock.advance(4*time.Hour - 10*time.Minute)
			}
			_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "readiness", Op: "offer"})
			if frame.Type != "closed" || !o.offeredAt.IsZero() {
				t.Fatal("offer revived an expired hard cap", frame)
			}
		})
	}
}

func TestFirstOfferRequiresCurrentServerAuthority(t *testing.T) {
	if !privilegedHoldOp("offer") {
		t.Fatal("offer is not fenced by server exec")
	}
	for _, wrongUID := range []bool{false, true} {
		o, _ := noticeOwner(t, 1800, 300)
		o = newHoldOwner(t.Context(), o.runtime, o.config, 7)
		t.Cleanup(o.close)
		req := holdRequest{Version: holdProtocol, UID: "uid", Generation: 2, OperationID: "readiness", Op: "offer"}
		if wrongUID {
			req.UID = "other"
			req.Generation = 1
		}
		_, frame, _, _ := o.admit(t.Context(), req)
		if frame.Type != "refused" || !o.offeredAt.IsZero() {
			t.Fatal("stale authority changed the first offer", frame)
		}
	}
}

func TestFirstOfferAfterFailedRerunKeepsBudget(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	_, opened, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "claim", Op: "pickup"})
	clock.advance(10 * time.Second)
	if o.finishAuthored(t.Context(), holdCommandResult{request: holdRequest{Generation: 1, OperationID: "fix"}, code: 7}) {
		t.Fatal("failed rerun ended early")
	}
	failed := clock.Now()
	clock.advance(30 * time.Second)
	_, offered, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 2, OperationID: "readiness", Op: "offer"})
	if offered.Type != "held" || !offered.HeldSince.Equal(failed) || !offered.OfferedAt.Equal(clock.Now()) || !offered.OpenBy.Equal(opened.OpenBy) {
		t.Fatal("new generation lost its clocks or renewed the shared budget", offered, opened)
	}
}
