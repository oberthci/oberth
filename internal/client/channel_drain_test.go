package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// Exercise five injected minutes with both server handover response shapes.
func TestChannelSurvivesFiveMinuteServerDrain(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			for _, stage := range []string{"standing", "snapshot", "history", "run_list", "run_hold_list", "hold-events"} {
				t.Run(stage, func(t *testing.T) { testChannelDrain(t, status, stage) })
			}
		})
	}
}

type channelDrainFixture struct {
	t                  *testing.T
	start, now         time.Time
	status             int
	stage              string
	cancel             context.CancelFunc
	delivered, drained bool
}

func testChannelDrain(t *testing.T, status int, stage string) {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f := &channelDrainFixture{t: t, start: time.Unix(1, 0), now: time.Unix(1, 0), status: status, stage: stage, cancel: cancel}
	cfg := bridgeProfile(t, roundTrip(f.roundTrip))
	cfg.Channel = true
	cfg.Config.Now = func() time.Time { return f.now }
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error { f.now = f.now.Add(d); return ctx.Err() }
	seedChannelCursor(t, cfg)
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := disk.save(channelCursor{Sequence: 7}); err != nil {
		t.Fatal(err)
	}
	disk.close()
	remote, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	b := &bridge{client: remote, config: cfg, ctx: ctx, backgroundCtx: ctx, cancel: cancel, out: &bytes.Buffer{}}
	err = b.watchChannel()
	notices := channelNotices(t, b)
	if !f.drained || f.now.Sub(f.start) < 5*time.Minute || len(notices) != 1 || notices[0].Meta["event_id"] != "2" || notices[0].Meta["sequence"] != "8" {
		t.Fatalf("elapsed=%s notices=%+v err=%v", f.now.Sub(f.start), notices, err)
	}
	disk, err = openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if disk.cursor.EventID != 2 || disk.cursor.Sequence != 8 {
		t.Fatal("event was not durably reserved", disk.cursor)
	}
}

func channelDrainStage(name string, q apicontract.EventsWaitArgs) string {
	if name != "events_wait" {
		return name
	}
	if !q.Snapshot {
		return "standing"
	}
	if q.AfterID == nil {
		return "snapshot"
	}
	if len(q.RunIDs) > 0 {
		return "hold-events"
	}
	return "history"
}

func (f *channelDrainFixture) roundTrip(r *http.Request) (*http.Response, error) {
	req := readBridgeRequest(r)
	if req.Method == apicontract.SessionEndMethod {
		return protocolResponse(r, 202, nil), nil
	}
	var p struct {
		Name      string
		Arguments apicontract.EventsWaitArgs
	}
	if err := json.Unmarshal(req.Params, &p); err != nil {
		f.t.Fatal(err)
	}
	if f.stage == channelDrainStage(p.Name, p.Arguments) && f.now.Sub(f.start) < 5*time.Minute {
		f.drained = true
		return channelDrainResponse(r, req, f.status), nil
	}
	switch p.Name {
	case "run_list":
		if f.stage == "run_hold_list" || f.stage == "hold-events" {
			return channelTestResult(r, req, apicontract.RunPage{Runs: []apicontract.RunRecord{firstChannelRun()}}), nil
		}
		return channelTestResult(r, req, apicontract.RunPage{}), nil
	case "run_hold_list":
		return channelTestResult(r, req, apicontract.HoldPage{}), nil
	case "events_wait":
		return f.events(r, req, p.Arguments)
	}
	f.t.Fatal("unexpected tool", p.Name)
	return nil, context.Canceled
}

func (f *channelDrainFixture) events(r *http.Request, req rpcRequest, q apicontract.EventsWaitArgs) (*http.Response, error) {
	if q.Snapshot {
		return channelTestResult(r, req, apicontract.EventResult{EventPage: model.EventPage{NextAfterID: 1}}), nil
	}
	if f.delivered {
		if q.AfterID == nil || *q.AfterID != 2 {
			f.t.Fatal("delivered event cursor lost", q)
		}
		f.cancel()
		return nil, context.Canceled
	}
	if q.AfterID == nil || *q.AfterID != 1 {
		f.t.Fatal("read lost cursor", q)
	}
	f.delivered = true
	return channelTestResult(r, req, apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 2, Kind: "run.finished", RunID: "invented-run"}}, NextAfterID: 2}}), nil
}

func channelDrainResponse(r *http.Request, req rpcRequest, status int) *http.Response {
	problem := map[string]string{"code": "unavailable", "reason": "Server is restarting.", "remedy": "Read state after reconnecting."}
	if status == http.StatusServiceUnavailable {
		return protocolResponse(r, status, problem)
	}
	return protocolResponse(r, status, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32001, "message": "Server is restarting.", "data": problem}})
}

func TestChannelCatchUpDrainDoesNotStopWatch(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			now := time.Unix(1, 0)
			cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
				return channelDrainResponse(r, readBridgeRequest(r), status), nil
			}))
			cfg.Channel = true
			cfg.Config.Now = func() time.Time { return now }
			cfg.Config.Wait = func(ctx context.Context, d time.Duration) error { now = now.Add(d); return ctx.Err() }
			remote, err := bridgeClient(cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer remote.Close()
			stopped := false
			b := &bridge{client: remote, config: cfg, ctx: t.Context(), backgroundCtx: t.Context(), cancel: func() { stopped = true }, out: &bytes.Buffer{}}
			b.channelTool(t.Context(), rpcRequest{ID: json.RawMessage(`1`), Params: json.RawMessage(`{"name":"channel_catch_up","arguments":{"event_id":0}}`)})
			if stopped || b.channelErr != nil {
				t.Fatal("drain stopped standing watch", b.channelErr)
			}
			var reply struct{ Error json.RawMessage }
			if json.Unmarshal(b.out.(*bytes.Buffer).Bytes(), &reply) != nil || len(reply.Error) == 0 {
				t.Fatal("catch-up did not return its bounded read failure")
			}
		})
	}
}
