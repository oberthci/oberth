package argojob_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/admissioncontract"
	"github.com/oberthci/oberth/internal/argojob"
	"github.com/oberthci/oberth/internal/argojob/fake"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/publicerr"
)

func TestHoldSecondFixBudgetExcludesIdle(t *testing.T) {
	for _, duration := range []int64{1000, 10000} {
		t.Run(fmt.Sprint(duration), func(t *testing.T) {
			f := nativeDeadlineResume(t)
			f.request.Hold.Generation = 2
			w := f.config.Workflows.(*fake.Workflows).Object
			n := w.Status.Nodes[f.request.Hold.NodeID]
			n.StartedAt.Time = f.request.Hold.HeldSince.Add(-time.Minute)
			w.Status.Nodes[n.ID] = n
			f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
				generation, id := frameIdentity(q.Command)
				if q.Command[1] == "status" && id == "" {
					generation = 2
				}
				kind := "held"
				if q.Command[1] == "rerun" {
					f.dispatches++
					kind = "rerunning"
				}
				_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
				return json.NewEncoder(q.Err).Encode(map[string]any{"t": kind, "generation": generation, "operation_id": id, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 60000, "command_duration_ms": duration})
			}
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			if duration == 10000 {
				checkListedHold(t, rows, "native deadline too soon")
				return
			}
			checkListedHold(t, rows, "")
			compositionOK(t, e.HoldResume(t.Context(), f.request))
			if f.dispatches != 1 {
				t.Fatal("second fix was not dispatched", f.dispatches)
			}
		})
	}
}

func TestHoldNoticeKeepsConfiguredTTLWithNativeDeadline(t *testing.T) {
	f := nativeDeadlineResume(t)
	var notice model.HeldNotice
	f.config.Reporter.(*reportSpy).HeldFunc = func(_ context.Context, h model.HeldNotice) error { notice = h; return nil }
	compositionOK(t, newTestExecutor(t, f.config).ObserveHoldsForTest(t.Context(), f.request.Binding))
	if !notice.HoldDeadline.Equal(compositionClock().Add(10 * time.Second)) {
		t.Fatal("notice lost native hold deadline", notice)
	}
	if notice.SecondsAfterOpen != 1200 {
		t.Fatal("notice lost the configured TTL", notice)
	}
}

func TestHoldNoticeDeadlineSurvivesSlowPauseWrite(t *testing.T) {
	for _, kind := range []string{"native deadline", "relative reply"} {
		t.Run(kind, func(t *testing.T) {
			f := nativeDeadlineResume(t)
			now := compositionClock()
			end := now.Add(10 * time.Second)
			if kind == "relative reply" {
				f = liveResume(t)
				f.pods.ExecFunc = actionableTransport(f, 1)
				end = now.Add(time.Minute)
			}
			workflows := f.config.Workflows.(*fake.Workflows)
			f.config.Now = func() time.Time { return now }
			f.config.HoldListeners = &pauseListener{listened: true}
			workflows.BeforePatch = func() { now = now.Add(3 * time.Second) }
			var notice model.HeldNotice
			f.config.Reporter.(*reportSpy).HeldFunc = func(_ context.Context, h model.HeldNotice) error {
				notice = h
				return nil
			}
			e := newTestExecutor(t, f.config)
			compositionOK(t, e.ObserveHoldsForTest(t.Context(), f.request.Binding))
			r, err := f.config.Runs.Run(t.Context(), f.request.Binding.RunID)
			compositionOK(t, err)
			rows, err := e.LiveHolds(t.Context(), r)
			compositionOK(t, err)
			h := checkListedHold(t, rows, "")
			if workflows.Patches != 1 || !h.HoldDeadline.IsZero() || !h.OpenBy.Equal(notice.OpenBy) {
				t.Fatal("fixture or live deadline changed", workflows.Patches, h, notice)
			}
			if !notice.HoldDeadline.Equal(end) || (kind == "native deadline" && !notice.OpenBy.Equal(end)) {
				t.Fatalf("opening promised %v (open by %v), want %v", notice.HoldDeadline, notice.OpenBy, end)
			}
		})
	}
}

func TestHoldInputTimeoutDispatchTypedReason(t *testing.T) {
	f := liveResume(t)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		generation, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "refused", "generation": generation, "operation_id": id, "refusal": "hold_input_timeout", "reason": "input check timed out"})
	}
	err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	p := publicerr.Classify(err)
	if err == nil || p.ID != "hold_input_timeout" || p.Reason() != "input check timed out" {
		t.Fatal("timeout lost typed reason", err)
	}
	compositionOK(t, publicerr.CheckMessage(p.Reason(), 40))
}

func TestHoldCommandDurationClamped(t *testing.T) {
	for _, duration := range []int64{math.MinInt64, -1, 0, 1000, math.MaxInt64} {
		t.Run(fmt.Sprint(duration), func(t *testing.T) {
			f := nativeDeadlineResume(t)
			f.request.Hold.Generation = 2
			f.pods.ExecFunc = func(_ context.Context, q argojob.ExecRequest) error {
				_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
				return json.NewEncoder(q.Err).Encode(map[string]any{"t": "held", "generation": 2, "heldSince": f.request.Hold.HeldSince, "offered_at": f.request.Hold.HeldSince, "ttl": 1200, "remaining_ms": 60000, "command_duration_ms": duration})
			}
			e := newTestExecutor(t, f.config)
			rows, err := e.Holds(t.Context(), f.request.Binding)
			compositionOK(t, err)
			reason := ""
			if duration == math.MaxInt64 {
				reason = "native deadline too soon"
			}
			h := checkListedHold(t, rows, reason)
			want := min(max(0, duration), admissioncontract.MaxHoldTTL.Milliseconds())
			if h.CommandDurationMS != want {
				t.Fatal("untrusted duration escaped bounds", h.CommandDurationMS, want)
			}
			if reason != "" {
				assertDeadlineResumeRefusal(t, f, e, reason)
			}
		})
	}
}

func TestHoldInputCancellationDispatchTypedReason(t *testing.T) {
	f := liveResume(t)
	transport := f.pods.ExecFunc
	f.pods.ExecFunc = func(ctx context.Context, q argojob.ExecRequest) error {
		if q.Command[1] != "rerun" {
			return transport(ctx, q)
		}
		generation, id := frameIdentity(q.Command)
		_, _ = fmt.Fprint(q.Err, "oberth-hold: ")
		return json.NewEncoder(q.Err).Encode(map[string]any{"t": "refused", "generation": generation, "operation_id": id, "refusal": "hold_input_canceled", "reason": "input check canceled"})
	}
	err := newTestExecutor(t, f.config).HoldResume(t.Context(), f.request)
	p := publicerr.Classify(err)
	if err == nil || p.ID != "hold_input_canceled" || p.Reason() != "input check canceled" {
		t.Fatal("cancellation lost typed reason", err)
	}
	compositionOK(t, publicerr.CheckMessage(p.Reason(), 40))
}

func TestHoldFallbackBudgetDoesNotOverflow(t *testing.T) {
	f := nativeDeadlineResume(t)
	w := f.config.Workflows.(*fake.Workflows).Object
	n := w.Status.Nodes[f.request.Hold.NodeID]
	n.StartedAt.Time = compositionClock().AddDate(-400, 0, 0)
	w.Status.Nodes[n.ID] = n
	e := newTestExecutor(t, f.config)
	rows, err := e.Holds(t.Context(), f.request.Binding)
	compositionOK(t, err)
	checkListedHold(t, rows, "native deadline too soon")
	assertDeadlineResumeRefusal(t, f, e, "native deadline too soon")
}
