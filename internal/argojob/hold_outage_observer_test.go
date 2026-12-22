package argojob_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/argojob"
	kexec "k8s.io/client-go/util/exec"
)

func TestRecoveredObserverOffersNoticeOnceAcrossRestart(t *testing.T) {
	f := liveResume(t)
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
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
	if !strings.Contains(logs.String(), `"msg":"hold availability"`) || strings.Contains(logs.String(), "offer_error") {
		t.Fatal("successful offer must log availability without an offer error", logs.String())
	}
	now = now.Add(4 * time.Minute)
	restarted := newTestExecutor(t, f.config)
	compositionOK(t, restarted.ObserveHoldsForTest(t.Context(), f.request.Binding))
	again := onlyLiveHold(t, restarted, r)
	if offers != 1 || !again.OfferedAt.Equal(first.OfferedAt) || !again.OpenBy.Equal(first.OpenBy) || again.RemainingMS != 60000 {
		t.Fatal("server recreation renewed or lost notice", offers, again)
	}
}

// A failed offer leaves the observed hold; the next observation offers it.
func TestHoldOfferFailureKeepsObservedHold(t *testing.T) {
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
	if h := onlyLiveHold(t, e, r); h.AvailabilityUnknown || !h.Actionable || !h.OfferedAt.IsZero() {
		t.Fatal("failed offer hid the hold or invented an offer time", h)
	}
	broken = false
	compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
	if h := onlyLiveHold(t, e, r); h.AvailabilityUnknown || !h.Actionable || !h.OfferedAt.Equal(compositionClock()) {
		t.Fatal("recovered offer was not recorded", h)
	}
}

// #2679 carries live holds through an upgrade. The helper of a Pod made by
// the previous release has no offer operation: its client exits 120. The hold
// keeps its own notice clock and stays actionable, as before this release.
func TestCarriedPreviousReleaseHoldStaysActionable(t *testing.T) {
	f := liveResume(t)
	var logs bytes.Buffer
	f.config.Logger = slog.New(slog.NewJSONHandler(&logs, nil))
	now := compositionClock()
	end := now.Add(5 * time.Minute)
	f.config.Now = func() time.Time { return now }
	offers := 0
	f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
		if q.Command[1] == "offer" {
			offers++
			now = now.Add(30 * time.Second)
			_, _ = fmt.Fprintln(q.Err, "oberth-hold: invalid request")
			return kexec.CodeExitError{Code: 120, Err: fmt.Errorf("helper exit 120")}
		}
		_, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": 1, "operation_id": id, "heldSince": compositionClock(), "ttl": 1200, "remaining_ms": end.Sub(now).Milliseconds(), "open_by": end, "clock_reason": "notice window"})
	}
	e := newTestExecutor(t, f.config)
	r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
	compositionOK(t, err)
	compositionOK(t, e.ObserveHoldPassesForTest(t.Context(), f.request.Binding, 2))
	if h := onlyLiveHold(t, e, r); offers != 2 || h.AvailabilityUnknown || !h.Actionable || !h.OpenBy.Equal(end) {
		t.Fatal("previous-release hold lost its actionability or notice", offers, h)
	}
	if strings.Contains(logs.String(), `"msg":"hold clock update failed"`) || strings.Count(logs.String(), `"offer_error":"helper exit 120"`) != 1 {
		t.Fatal("carried hold must log its offer failure once with availability", logs.String())
	}
}

func TestHoldOfferWithoutTimestampRecordsNoOffer(t *testing.T) {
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
	if h := onlyLiveHold(t, e, r); h.AvailabilityUnknown || !h.Actionable || !h.OfferedAt.IsZero() {
		t.Fatal("unconfirmed first-offer time was recorded or hid the hold", h)
	}
}
