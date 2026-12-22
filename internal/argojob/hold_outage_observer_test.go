package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
)

func TestRecoveredObserverOffersNoticeOnceAcrossRestart(t *testing.T) {
	f := liveResume(t)
	now := compositionClock().Add(10 * time.Minute)
	failed := compositionClock()
	var offered time.Time
	offers := 0
	f.config.Now = func() time.Time { return now }
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, id := frameIdentity(q.Command)
		if q.Command[1] == "offer" {
			offers++
			if offered.IsZero() {
				offered = now
			}
		}
		end := failed.Add(4 * time.Hour)
		if !offered.IsZero() {
			end = offered.Add(5 * time.Minute)
		}
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{
			"t": "held", "generation": 1, "operation_id": id, "heldSince": failed, "offered_at": offered,
			"ttl": 1800, "remaining_ms": end.Sub(now).Milliseconds(), "open_by": end, "clock_reason": "notice window",
		})
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	first := onlyLiveHold(t, e, r)
	if offers != 1 || !first.HeldSince.Equal(failed) || !first.OfferedAt.Equal(now) || !first.OpenBy.Equal(now.Add(5*time.Minute)) {
		t.Fatal("first recovery observation lost failure/offer times", offers, first)
	}
	now = now.Add(4 * time.Minute)
	restarted := newTestExecutor(t, f.config)
	compositionOK(t, restarted.ObserveHoldsForTest(t.Context(), f.request.Binding))
	again := onlyLiveHold(t, restarted, r)
	if offers != 1 || !again.OfferedAt.Equal(first.OfferedAt) || !again.OpenBy.Equal(first.OpenBy) || again.RemainingMS != 60000 {
		t.Fatal("server recreation renewed or lost notice", offers, again)
	}
}

func TestHoldOfferTransportFailureStaysUnavailable(t *testing.T) {
	f := liveResume(t)
	broken := true
	var offered time.Time
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if broken && q.Command[1] == "offer" {
			return fmt.Errorf("offer transport unavailable")
		}
		if q.Command[1] == "offer" {
			offered = compositionClock()
		}
		_, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": 1, "operation_id": id, "heldSince": compositionClock(), "offered_at": offered, "ttl": 1200, "remaining_ms": 60000})
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if h := onlyLiveHold(t, e, r); !h.AvailabilityUnknown || h.Actionable {
		t.Fatal("failed offer became actionable", h)
	}
	broken = false
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if h := onlyLiveHold(t, e, r); h.AvailabilityUnknown || !h.Actionable {
		t.Fatal("recovered offer stayed unavailable", h)
	}
}

func TestHoldOfferWithoutTimestampStaysUnavailable(t *testing.T) {
	f := liveResume(t)
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		_, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": 1, "operation_id": id, "heldSince": compositionClock(), "ttl": 1200, "remaining_ms": 60000})
	}
	e := newTestExecutor(t, f.config)
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	if h := onlyLiveHold(t, e, r); !h.AvailabilityUnknown || h.Actionable {
		t.Fatal("unconfirmed first-offer time became actionable", h)
	}
}
