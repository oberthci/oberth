package argojob

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

type noticeWaitPods struct{ Pods }

func (noticeWaitPods) Exec(_ context.Context, q ExecRequest) error {
	_, err := fmt.Fprint(q.Err, `oberth-hold: {"t":"held","generation":1,"operation_id":"siblings","remaining_ms":300000,"open_by":"2026-01-01T00:05:00Z","ttl_paused":true,"clock_reason":"sibling wait; 4h cap"}`)
	return err
}

func TestNoticePauseKeepsLimitingClockReason(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprint(native), func(t *testing.T) {
			e := &Executor{config: Config{Pods: noticeWaitPods{}, ObservationTimeout: time.Minute}}
			h := model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1, PodUID: "uid"}, RemainingMS: 600000, ClockReason: "notice window"}
			wantRemaining, wantReason := int64(300000), "sibling wait; 4h cap"
			wantOpenBy := time.Date(2026, 1, 1, 0, 5, 0, 0, time.UTC)
			if native {
				h.RemainingMS = 10000
				h.OpenBy = time.Date(2026, 1, 1, 0, 0, 10, 0, time.UTC)
				wantOpenBy = h.OpenBy
				h.ClockReason = "native deadline"
				wantRemaining, wantReason = 10000, "native deadline"
			}
			e.setHoldWait(t.Context(), &h, true)
			if h.RemainingMS != wantRemaining || h.ClockReason != wantReason || !h.OpenBy.Equal(wantOpenBy) || !h.TTLPaused {
				t.Fatal("pause lost limiting clock", h)
			}
		})
	}
}

func TestHoldClockPlainSentence(t *testing.T) {
	for _, mode := range []string{"notice", "pickup", "native", "cap"} {
		t.Run(mode, func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			clock.advance(time.Minute)
			if mode != "notice" {
				o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "operator", Op: "pickup"})
			}
			if mode == "native" {
				o.nativeDeadline = clock.Now().Add(2 * time.Minute)
			}
			if mode == "cap" {
				o.deadline = o.since.Add(5 * time.Hour)
			}
			want := "oberth-hold: held until " + clock.Now().Add(o.timeLeft()).UTC().Format("15:04") + " UTC; repair or release it.\n"
			var out bytes.Buffer
			o.logHoldClock(&out)
			if out.String() != want {
				t.Fatalf("got %q, want %q", out.String(), want)
			}
		})
	}
}

func TestPausedHoldClockPlainSentence(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprint(native), func(t *testing.T) {
			o, clock := noticeOwner(t, 1800, 300)
			o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "siblings", Op: "pause"})
			clock.advance(time.Hour)
			deadline := o.since.Add(4 * time.Hour)
			if native {
				o.nativeDeadline = clock.Now().Add(2 * time.Minute)
				deadline = o.nativeDeadline
			}
			want := "oberth-hold: held while sibling steps finish, until " + deadline.UTC().Format("15:04") + " UTC at the latest; repair or release it.\n"
			var out bytes.Buffer
			o.logHoldClock(&out)
			if out.String() != want {
				t.Fatalf("got %q, want %q", out.String(), want)
			}
		})
	}
}

func TestInactiveHoldClockDoesNotLog(t *testing.T) {
	for _, closed := range []bool{false, true} {
		t.Run(fmt.Sprint(closed), func(t *testing.T) {
			o, _ := noticeOwner(t, 1800, 300)
			o.closed = closed
			if !closed {
				o.rerun = &holdRequest{Generation: 1, OperationID: "rerun"}
			}
			var out bytes.Buffer
			o.logHoldClock(&out)
			if out.Len() != 0 {
				t.Fatal("inactive hold logged a clock", out.String())
			}
		})
	}
}
