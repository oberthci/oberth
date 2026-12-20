package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelSurvivesFiveMinuteRefusal(t *testing.T) {
	started := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	now := started
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	cfg := bridgeProfile(t, channelRefusalTransport(t, &now, cancel))
	cfg.Config.Now = func() time.Time { return now }
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error { now = now.Add(d); return ctx.Err() }
	cfg.Channel = true
	seedChannelCursor(t, cfg)
	// Keep the sequence from the previous process even when its cursor is zero.
	if err := WritePrivate(filepath.Join(cfg.Base, cfg.Profile, "channel.json"), []byte(`{"event_id":0,"sequence":7}`)); err != nil {
		t.Fatal(err)
	}
	remote, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	b := &bridge{client: remote, config: cfg, ctx: ctx, backgroundCtx: ctx, cancel: cancel, out: &bytes.Buffer{}}
	err = b.watchChannel()
	notices := channelNotices(t, b)
	if len(notices) != 1 || notices[0].Meta["event_id"] != "1" || notices[0].Meta["sequence"] != "8" {
		t.Fatal("outage lost or duplicated event", notices, err)
	}
	if now.Sub(started) < 5*time.Minute {
		t.Fatal("outage was not exercised")
	}

}

func channelTestResult(r *http.Request, req rpcRequest, value any) *http.Response {
	payload, _ := json.Marshal(value)
	return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"resultType": "complete", "content": []map[string]string{{"type": "text", "text": string(payload)}}, "isError": false}})
}

func TestChannelRestartSummarizesThreeHundredFacts(t *testing.T) {
	j := &channelJournal{t: t}
	for i := range 300 {
		j.appendEvent(int64(i + 601))
	}
	data, _ := json.Marshal(model.HeldNotice{NodeID: "node"})
	j.events[199] = model.AgentEvent{ID: 800, RunID: "invented-run", Kind: "run.held", Data: data}
	bindings := fake.Bindings()
	j.holds = []model.AgentEvent{snapshotChannelHold(900, false)}
	bindings.EventsWait.Handler = j
	bindings.RunHoldList.Handler = &fake.Handler[apicontract.RunHoldListArgs, apicontract.HoldPage]{Value: apicontract.HoldPage{Holds: firstChannelRun().Holds}}
	b, cfg := channelBootstrapBridge(t, bindings)
	if err := b.channelDisk.save(channelCursor{EventID: 600, Sequence: 7}); err != nil {
		t.Fatal(err)
	}
	// The fixture's owned current hold is event 800, before the end at 900.
	if err := b.startChannelAtEnd(); err != nil {
		t.Fatal(err)
	}
	notices := channelNotices(t, b)
	if len(notices) != 2 || notices[0].Meta["event_id"] != "900" || notices[0].Meta["sequence"] != "8" || notices[1].Content != `300 older facts; channel_catch_up {"event_id":600}` || notices[1].Meta["sequence"] != "9" {
		t.Fatal("restart replayed stale facts or lost its sequence", notices)
	}
	b.channelDisk.close()
	disk, err := openChannelDisk(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer disk.close()
	if disk.cursor.EventID != 900 || disk.cursor.Sequence != 9 {
		t.Fatal("restart boundary lost", disk.cursor)
	}
}

func TestChannelStopNoticeOnce(t *testing.T) {
	b, _ := firstChannelBridge(t, false)
	b.stopChannel(context.Canceled)
	b.stopChannel(context.DeadlineExceeded)
	notices := channelNotices(t, b)
	if len(notices) != 1 || notices[0].Meta["kind"] != "channel_stopped" ||
		!strings.Contains(notices[0].Content, "Channel stopped") ||
		!strings.Contains(notices[0].Content, "channel_catch_up") ||
		!strings.Contains(notices[0].Content, "event_id") {
		t.Fatal("missing or repeated stop notice", notices)
	}
}

func TestChannelCatchUpThreeHundredFacts(t *testing.T) {
	j := &channelJournal{t: t}
	for i := range 300 {
		j.appendEvent(int64(i + 601))
	}
	bindings := fake.Bindings()
	bindings.EventsWait.Handler = j
	b, _ := channelBootstrapBridge(t, bindings)
	result, err := b.channelCatchUp(t.Context(), 600)
	if err != nil || len(result.Facts) != 300 || result.NextEventID != 900 || result.HasMore {
		t.Fatal("restart history lost", len(result.Facts), result.NextEventID, err)
	}
	for i, fact := range result.Facts {
		if fact.Meta["event_id"] != strconv.Itoa(i+601) {
			t.Fatal("history reordered", i, fact)
		}
	}
}

func channelNotices(t *testing.T, b *bridge) []channelNotice {
	t.Helper()
	notices := []channelNotice{}
	decoder := json.NewDecoder(b.out.(*bytes.Buffer))
	for {
		var wire struct{ Params channelNotice }
		err := decoder.Decode(&wire)
		if err == io.EOF {
			return notices
		}
		if err != nil {
			t.Fatal(err)
		}
		notices = append(notices, wire.Params)
	}
}

func TestChannelChangedIdentityStopsBeforeResend(t *testing.T) {
	for _, file := range []string{"token", "installation.json", "admin.key", "certificate"} {
		t.Run(file, func(t *testing.T) {
			checkChannelIdentityResend(t, file)
		})
	}
}

func checkChannelIdentityResend(t *testing.T, file string) {
	t.Helper()
	attempts := 0
	cfg, peers, _, _, _ := tlsBridgeConfig(t)
	renewCfg := cfg
	retryTransport := roundTrip(func(*http.Request) (*http.Response, error) {
		attempts++
		if attempts > 1 {
			return nil, context.Canceled
		}
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	})
	cfg.Channel = true
	now := cfg.Config.Now()
	cfg.Config.Now = func() time.Time { return now }
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error {
		now = now.Add(d)
		if file == "certificate" {
			renewBridgeIdentity(ctx, t, renewCfg, peers)
			return nil
		}
		text := []byte("replacement-identity")
		if file == "installation.json" {
			text = []byte(`{"server_url":"https://127.0.0.2","uplink":true}`)
		}
		return WritePrivate(filepath.Join(cfg.Base, cfg.Profile, file), text)
	}
	remote, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	remote.http.Transport = retryTransport
	b := &bridge{client: remote, config: cfg, ctx: t.Context(), backgroundCtx: t.Context(), cancel: func() {}, out: &bytes.Buffer{}}
	err = b.watchChannel()
	checkChannelIdentityAfterOutage(t, file, attempts, err)
	if file == "certificate" {
		return
	}
	b.stopChannel(err)
	notices := channelNotices(t, b)
	if len(notices) != 1 || notices[0].Content != "Channel stopped. Restart it, then use channel_catch_up with the last received event_id." {
		t.Fatal("missing stop notice", notices)
	}
}

func checkChannelIdentityAfterOutage(t *testing.T, file string, attempts int, err error) {
	t.Helper()
	if file == "certificate" {
		if !errors.Is(err, context.Canceled) || attempts != 2 {
			t.Fatal("renewed certificate stopped the channel before resend", attempts, err)
		}
		return
	}
	if err == nil || attempts != 1 || !strings.Contains(err.Error(), "Client profile is invalid.") {
		t.Fatal("replacement profile was used", attempts, err)
	}
}

func TestChannelCatchUpOutageDoesNotStopWatch(t *testing.T) {
	for _, cause := range []error{
		&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED},
		&net.OpError{Op: "read", Err: syscall.ETIMEDOUT},
		&net.OpError{Op: "dial", Err: syscall.ENETUNREACH},
		&net.OpError{Op: "dial", Err: syscall.EHOSTUNREACH},
		&net.OpError{Op: "dial", Err: syscall.ENETDOWN},
	} {
		t.Run(cause.Error(), func(t *testing.T) { testChannelCatchUpOutage(t, cause) })
	}
}

func testChannelCatchUpOutage(t *testing.T, cause error) {
	t.Helper()
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	cfg := bridgeProfile(t, roundTrip(func(*http.Request) (*http.Response, error) {
		return nil, cause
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
		t.Fatal("transient catch-up ended the channel", b.channelErr)
	}
	var wire struct{ Error json.RawMessage }
	if err := json.Unmarshal(b.out.(*bytes.Buffer).Bytes(), &wire); err != nil || len(wire.Error) == 0 {
		t.Fatal("catch-up did not report its failed read", err)
	}
}

func channelRefusalTransport(t *testing.T, now *time.Time, cancel context.CancelFunc) http.RoundTripper {
	t.Helper()
	delivered := false
	started := *now
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		if req.Method == apicontract.SessionEndMethod {
			return protocolResponse(r, 202, nil), nil
		}
		var params struct {
			Name      string
			Arguments apicontract.EventsWaitArgs
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			t.Fatal(err)
		}
		if params.Name == "run_list" {
			return channelTestResult(r, req, apicontract.RunPage{}), nil
		}
		q := params.Arguments
		if q.Snapshot {
			return channelTestResult(r, req, apicontract.EventResult{}), nil
		}
		if now.Sub(started) < 5*time.Minute {
			return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		}
		if *q.AfterID == 0 {
			if delivered {
				t.Error("event delivered twice")
			}
			delivered = true
			return channelTestResult(r, req, apicontract.EventResult{EventPage: model.EventPage{Events: []model.AgentEvent{{ID: 1, Kind: "run.finished", RunID: "invented-run"}}, NextAfterID: 1}}), nil
		}
		cancel()
		return nil, context.Canceled
	})
}
