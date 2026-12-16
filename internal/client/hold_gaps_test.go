package client

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/oberthci/oberth/internal/apicontract"
)

func TestHoldGapsCLIAttribution(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "lane-ct")
	for _, tool := range []string{"run_hold_exec", "run_hold_claim", "run_resume", "run_wait", "events_wait"} {
		t.Run(tool, func(t *testing.T) {
			checkHoldCLIAttribution(t, tool)
		})
	}
}

func checkHoldCLIAttribution(t *testing.T, tool string) {
	t.Helper()
	called := false
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c, err := New(Config{Options: Options{URL: "https://example.test"}, Transport: roundTrip(func(r *http.Request) (*http.Response, error) {
		called = true
		cancel()
		wire := readBridgeRequest(r)
		meta := wire.Metadata().Meta
		var agent, host string
		_ = json.Unmarshal(meta[apicontract.ClientAgentMeta], &agent)
		_ = json.Unmarshal(meta[apicontract.ClientHostMeta], &host)
		if agent != "lane-ct" || host == "" || len(meta[apicontract.LeaseSessionMeta]) != 0 {
			t.Errorf("missing CLI attribution: agent=%q host-present=%v", agent, host != "")
		}
		return nil, io.EOF
	})})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	d, _ := toolDefinition(tool)
	input := `{"id":"12345678"}`
	if tool == "run_hold_exec" {
		input = `{"id":"12345678","argv":["true"]}`
	}
	if tool == "run_hold_claim" {
		input = `{"id":"12345678","step":"test","hold_generation":1}`
	}
	if tool == "events_wait" {
		input = `{"snapshot":true}`
	}
	_, _, _ = c.Call(ctx, d, json.RawMessage(input))
	if !called {
		t.Fatal("transport not called")
	}
}
