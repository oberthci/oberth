package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestWebHoldAndLogReadsArePassive(t *testing.T) {
	for _, tool := range []string{"run_hold_list", "run_logs", "run_wait", "events_wait"} {
		for _, client := range []string{"oberth-web", "OBERTH-WEB", "oberth", "agent"} {
			for _, passive := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/%t", tool, client, passive), func(t *testing.T) {
					checkPassiveHoldRead(t, tool, client, passive)
				})
			}
		}
	}
}

func TestHTTPLogReadIsPassive(t *testing.T) {
	called := false
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, c apicontract.Caller, _ apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
			called = true
			if !c.PassiveRead {
				t.Error("HTTP read can pick up a hold")
			}
			return func(context.Context) (apicontract.LogResult, error) { return apicontract.LogResult{}, nil }, nil
		})
	})
	assertSuccess(t, request(f, "GET", "/api/runs/12345678/logs", nil))
	if !called {
		t.Fatal("read not prepared")
	}
}

func TestHTTPContainerLogReadIsPassive(t *testing.T) {
	called := false
	f := setup(t, func(config *api.Config, _ *apicontract.Bindings) {
		config.Views.ContainerLog.Handler = apicontract.HandlerFunc[apicontract.ContainerArgs, apicontract.LogResult](func(_ context.Context, c apicontract.Caller, _ apicontract.ContainerArgs) (apicontract.Call[apicontract.LogResult], error) {
			called = true
			if !c.PassiveRead {
				t.Error("HTTP container-log view can pick up a hold")
			}
			return func(context.Context) (apicontract.LogResult, error) { return apicontract.LogResult{}, nil }, nil
		})
	})
	assertSuccess(t, request(f, "GET", "/api/runs/12345678/containerlog?node_id=node&container=main", nil))
	if !called {
		t.Fatal("container-log view not prepared")
	}
}

func checkPassiveHoldRead(t *testing.T, tool, client string, passive bool) {
	t.Helper()
	called := false
	f := setup(t, func(_ *api.Config, b *apicontract.Bindings) {
		check := func(c apicontract.Caller) {
			called = true
			if c.PassiveRead != passive {
				t.Error("wrong read intent", c.PassiveRead)
			}
		}
		b.RunHoldList.Handler = apicontract.HandlerFunc[apicontract.RunHoldListArgs, apicontract.HoldPage](func(_ context.Context, c apicontract.Caller, _ apicontract.RunHoldListArgs) (apicontract.Call[apicontract.HoldPage], error) {
			check(c)
			return func(context.Context) (apicontract.HoldPage, error) { return apicontract.HoldPage{}, nil }, nil
		})
		b.RunLogs.Handler = apicontract.HandlerFunc[apicontract.RunLogsArgs, apicontract.LogResult](func(_ context.Context, c apicontract.Caller, _ apicontract.RunLogsArgs) (apicontract.Call[apicontract.LogResult], error) {
			check(c)
			return func(context.Context) (apicontract.LogResult, error) { return apicontract.LogResult{}, nil }, nil
		})
		b.RunWait.Handler = apicontract.HandlerFunc[apicontract.RunWaitArgs, apicontract.WaitResult](func(_ context.Context, c apicontract.Caller, _ apicontract.RunWaitArgs) (apicontract.Call[apicontract.WaitResult], error) {
			check(c)
			return func(context.Context) (apicontract.WaitResult, error) { return apicontract.WaitResult{}, nil }, nil
		})
		b.EventsWait.Handler = apicontract.HandlerFunc[apicontract.EventsWaitArgs, apicontract.EventResult](func(_ context.Context, c apicontract.Caller, _ apicontract.EventsWaitArgs) (apicontract.Call[apicontract.EventResult], error) {
			check(c)
			return func(context.Context) (apicontract.EventResult, error) { return apicontract.EventResult{}, nil }, nil
		})
	})
	meta := apicontract.ClientMetadata()
	if passive {
		meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
	}
	meta[apicontract.ClientInfoMeta], _ = json.Marshal(map[string]string{"name": client, "version": "1"})
	args := map[string]any{"id": "12345678"}
	if tool == "events_wait" {
		args = map[string]any{"snapshot": true}
	}
	raw, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": "read", "method": "tools/call", "params": map[string]any{"name": tool, "arguments": args, "_meta": meta}})
	var wire apicontract.MCPRequest
	_ = json.Unmarshal(raw, &wire)
	r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
	r.Header = wire.Headers()
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Authorization", "Bearer valid")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	assertSuccess(t, w)
	if !called {
		t.Fatal("read not prepared")
	}
}
