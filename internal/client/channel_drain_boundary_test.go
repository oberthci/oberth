package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/publicerr"
)

func TestChannelDrainLeavesOrdinaryReadsBounded(t *testing.T) {
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			now := time.Unix(1, 0)
			start := now
			c := testClient(t, roundTrip(func(r *http.Request) (*http.Response, error) {
				return channelDrainResponse(r, readBridgeRequest(r), status), nil
			}), nil)
			defer c.Close()
			c.now = func() time.Time { return now }
			c.wait = func(ctx context.Context, d time.Duration) error { now = now.Add(d); return ctx.Err() }
			data, refused, err := c.Call(t.Context(), definition(t, "repo_list"), json.RawMessage(`{}`))
			if err != nil || !refused || now.Sub(start) >= 2*time.Minute || now.Sub(start) < time.Minute {
				t.Fatal("ordinary read changed its refusal or budget", now.Sub(start), refused, err)
			}
			if status == http.StatusOK {
				var p struct{ Reason string }
				if json.Unmarshal(data, &p) != nil || p.Reason != "Server is restarting." {
					t.Fatal("RPC refusal lost", string(data))
				}
			} else if _, ok := resultRefusal(data); !ok {
				t.Fatal("HTTP refusal lost", string(data))
			}
		})
	}
}

func TestChannelDrainStopsOnTerminalResponse(t *testing.T) {
	for _, tc := range []struct{ mode, reason string }{
		{"access", "Watch refused."},
		{"token", "Caller credentials are invalid."},
		{"protocol", "MCP protocol request was refused."},
		{"hold-unavailable", "Hold state unknown."},
		{"malformed", "Server reply is invalid."},
	} {
		t.Run(tc.mode, func(t *testing.T) { testChannelTerminalResponse(t, tc.mode, tc.reason) })
	}
}

func testChannelTerminalResponse(t *testing.T, mode, reason string) {
	t.Helper()
	now := time.Unix(1, 0)
	calls := 0
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		calls++
		if calls == 1 {
			return channelDrainResponse(r, req, http.StatusOK), nil
		}
		return channelTerminalResponse(r, req, mode), nil
	}))
	cfg.Channel = true
	cfg.Config.Now = func() time.Time { return now }
	cfg.Config.Wait = func(ctx context.Context, d time.Duration) error {
		now = now.Add(d)
		if now.Sub(time.Unix(1, 0)) > 3*time.Minute {
			t.Fatal("terminal response continued observation")
		}
		return ctx.Err()
	}
	remote, err := bridgeClient(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remote.Close()
	b := &bridge{client: remote, config: cfg, ctx: t.Context(), backgroundCtx: t.Context(), cancel: func() {}, out: &bytes.Buffer{}}
	err = b.watchChannel()
	if err == nil || channelOutage(err) || mode != "malformed" && calls != 2 {
		t.Fatal("terminal response retried or classified as outage", calls, err)
	}
	if !strings.Contains(err.Error(), reason) {
		t.Fatal("terminal response lost its reason", err)
	}
	b.stopChannel(err)
	b.stopChannel(err)
	notices := channelNotices(t, b)
	if len(notices) != 1 || notices[0].Content != "Channel stopped. Restart it, then use channel_catch_up with the last received event_id." {
		t.Fatal("stop notice changed", notices)
	}
}

func TestChannelBusyLockStopsWithOneNotice(t *testing.T) {
	b, cfg := firstChannelBridge(t, false)
	// The first bridge owns the profile's channel lock.
	stopped := &bridge{client: b.client, config: cfg, ctx: t.Context(), backgroundCtx: t.Context(), cancel: func() {}, out: &bytes.Buffer{}}
	err := stopped.watchChannel()
	if err == nil || channelOutage(err) {
		t.Fatal("busy lock did not stop observation", err)
	}
	stopped.stopChannel(err)
	stopped.stopChannel(err)
	notices := channelNotices(t, stopped)
	if len(notices) != 1 || notices[0].Content != "Another channel is using this uplink profile. Stop that channel before starting another." {
		t.Fatal("busy stop notice changed", notices)
	}
}

func TestChannelRestartKeepsPublicRefusal(t *testing.T) {
	data := []byte(`{"code":"unavailable","reason":"Server is restarting.","remedy":"Read state.","id":"invented-refusal"}`)
	err := channelRestartFailure(data, true)
	var problem *publicerr.Error
	if !channelOutage(err) || !errors.As(err, &problem) || problem.ID != "invented-refusal" || problem.Reason() != "Server is restarting." {
		t.Fatal("restart lost public diagnostic", err)
	}
}

func channelTerminalResponse(r *http.Request, req rpcRequest, mode string) *http.Response {
	switch mode {
	case "access":
		return protocolResponse(r, 403, map[string]string{"code": "forbidden", "reason": "Watch refused.", "remedy": "Check access."})
	case "token":
		return protocolResponse(r, 401, map[string]string{"code": "forbidden", "reason": "Caller credentials are invalid.", "remedy": "Reconnect with a current bearer or verified client certificate."})
	case "protocol":
		return protocolResponse(r, 503, map[string]any{"jsonrpc": "2.0", "id": req.ID, "error": map[string]any{"code": -32020, "data": map[string]string{"code": "unavailable", "reason": "Protocol refused.", "remedy": "Update the client."}}})
	case "hold-unavailable":
		result := map[string]any{"content": []map[string]string{{"type": "text", "text": `{"code":"unavailable","reason":"Hold state unknown.","remedy":"Read state."}`}}, "isError": true}
		return protocolResponse(r, 200, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}
	return protocolResponse(r, 503, map[string]string{"unexpected": "shape"})
}
