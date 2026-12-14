package argojob

import (
	"bytes"
	"context"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/model"
)

func TestPatchFactsClockAcceptsHelperRenewal(t *testing.T) {
	e := &Executor{config: Config{Pods: noticeWaitPods{}, ObservationTimeout: time.Minute}}
	h := model.LiveHold{HeldNotice: model.HeldNotice{Generation: 1, PodUID: "uid"}, RemainingMS: 297000, ClockReason: "notice window"}
	e.setHoldWait(t.Context(), &h, true)
	if h.RemainingMS != 300000 || !h.TTLPaused || h.ClockReason != "sibling wait; 4h cap" {
		t.Fatal("server retained a second, older hold clock", h)
	}
}

func TestPatchFactsClockChangesReachLog(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		o, _ := noticeOwner(t, 1800, 300)
		defer o.close()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var diagnostic bytes.Buffer
		ended := make(chan struct{})
		go func() { o.loop(ctx, nil, &diagnostic); close(ended) }()
		_, reply, _, _ := o.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "siblings", Op: "pause"})
		if reply.Type != "held" {
			t.Fatal(reply)
		}
		_, reply, _, _ = o.admit(ctx, holdRequest{Version: holdProtocol, UID: "uid", Generation: 1, OperationID: "operator", Op: "pickup"})
		if reply.Type != "held" || reply.RemainingMS != 1800000 || !reply.TTLPaused {
			t.Fatal(reply)
		}
		synctest.Wait()
		if !slices.Contains(strings.Split(strings.TrimSpace(diagnostic.String()), "\n"), "oberth-hold: held while sibling steps finish, until 04:00 UTC at the latest; repair or release it.") {
			t.Fatal("clock renewal missing from log", diagnostic.String())
		}
		cancel()
		<-ended
	})
}
