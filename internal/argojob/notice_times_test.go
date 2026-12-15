package argojob

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
	"github.com/oberthci/oberth/internal/service"
)

func TestNoticeTimesBeforeAndAfterLogPickup(t *testing.T) {
	o, clock := noticeOwner(t, 1800, 300)
	start := clock.Now()
	svc, _, caller := noticeReadService(t, o, clock)
	clock.advance(150 * time.Second)
	checkHelperNoticeTime(t, o, start.Add(300*time.Second))
	before := noticeList(t, svc, caller)
	if !before.OpenBy.Equal(start.Add(300*time.Second)) || before.SecondsAfterOpen != 1800 {
		t.Fatal("public notice lost clocks", before)
	}
	logs, err := svc.PrepareRunLogs(t.Context(), caller, apicontract.RunLogsArgs{ID: "abcdef01", Step: "build"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = logs(t.Context()); err != nil {
		t.Fatal(err)
	}
	h := noticeList(t, svc, caller)
	if !h.OpenBy.Equal(clock.Now().Add(30 * time.Minute)) {
		t.Fatal("pickup end differs", h)
	}
	if h.RemainingMS != (30*time.Minute).Milliseconds() || h.ClockReason != "assist window" {
		t.Fatal("pickup did not expose thirty-minute end", h)
	}
}

func checkHelperNoticeTime(t *testing.T, o *holdOwner, want time.Time) {
	t.Helper()
	_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
	raw, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err = json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if wire["open_by"] != want.Format(time.RFC3339Nano) {
		t.Fatalf("helper lost unopened deadline: %s", raw)
	}
}

func noticeList(t *testing.T, svc *service.Service, caller apicontract.Caller) model.LiveHold {
	t.Helper()
	list, err := svc.PrepareRunHoldList(t.Context(), caller, apicontract.RunHoldListArgs{ID: "abcdef01"})
	if err != nil {
		t.Fatal(err)
	}
	page, err := list(t.Context())
	if err != nil || len(page.Holds) != 1 {
		t.Fatal(page, err)
	}
	return page.Holds[0]
}

type noticeStatusPods struct {
	Pods
	frame holdFrame
}

func (p noticeStatusPods) Exec(_ context.Context, q ExecRequest) error {
	if _, err := fmt.Fprint(q.Err, "oberth-hold: "); err != nil {
		return err
	}
	return json.NewEncoder(q.Err).Encode(p.frame)
}

func TestNoticeTimesAndCapabilityThroughNativeStatus(t *testing.T) {
	for _, only := range []bool{false, true} {
		o, clock := noticeOwner(t, 1800, 300)
		o.config.patchOnly = only
		o.publishStatusLocked(false)
		_, frame, _, _ := o.admit(t.Context(), holdRequest{Version: holdProtocol, UID: "uid", Op: "status"})
		e := &Executor{config: Config{Pods: noticeStatusPods{frame: frame}, ObservationTimeout: time.Minute}}
		h := model.LiveHold{HeldNotice: model.HeldNotice{PodUID: "uid"}}
		if err := e.queryHoldStatus(t.Context(), &h); err != nil {
			t.Fatal(err)
		}
		if h.PatchOnly != only || h.SecondsAfterOpen != 1800 || !h.OpenBy.Equal(clock.Now().Add(300*time.Second)) {
			t.Fatal("status lost notice fields", h)
		}
	}
}
