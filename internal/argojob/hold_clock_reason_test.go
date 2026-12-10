package argojob

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

type noticeWaitPods struct{ Pods }

func (noticeWaitPods) Exec(_ context.Context, q ExecRequest) error {
	_, err := fmt.Fprint(q.Err, `oberth-hold: {"t":"held","generation":1,"operation_id":"siblings","remaining_ms":300000,"ttl_paused":true,"clock_reason":"sibling wait; 4h cap"}`)
	return err
}

func TestNoticePauseKeepsLimitingClockReason(t *testing.T) {
	for _, native := range []bool{false, true} {
		t.Run(fmt.Sprint(native), func(t *testing.T) {
			e := &Executor{config: Config{Pods: noticeWaitPods{}, ObservationTimeout: time.Minute}}
			h := model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1, PodUID: "uid"}, RemainingMS: 600000, ClockReason: "notice window"}
			wantRemaining, wantReason := int64(300000), "sibling wait; 4h cap"
			if native {
				h.RemainingMS = 10000
				h.ClockReason = "native deadline"
				wantRemaining, wantReason = 10000, "native deadline"
			}
			e.setHoldWait(t.Context(), &h, true)
			if h.RemainingMS != wantRemaining || h.ClockReason != wantReason || !h.TTLPaused {
				t.Fatal("pause lost limiting clock", h)
			}
		})
	}
}
