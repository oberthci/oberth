package client

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

// Host frames deliberately have no Oberth per-request metadata.
func (p *bridgePeer) hostSend(id any, method string, params any) {
	p.t.Helper()
	frame := map[string]any{"jsonrpc": "2.0", "method": method}
	if id != nil {
		frame["id"] = id
	}
	if params != nil {
		frame["params"] = params
	}
	if _, err := p.input.Write(append(mustJSON(frame), '\n')); err != nil {
		p.t.Fatal(err)
	}
}

func initializeHost(t *testing.T, p *bridgePeer) {
	t.Helper()
	p.hostSend("init", "initialize", map[string]any{
		"protocolVersion": "2025-06-18", "capabilities": map[string]any{},
		"clientInfo": map[string]string{"name": "example-host", "version": "1"},
	})
	data := p.frame()
	var reply struct {
		Error  any
		Result struct {
			ProtocolVersion string
			ServerInfo      struct{ Name, Version string }
			Capabilities    map[string]json.RawMessage
			Instructions    string
		}
	}
	if json.Unmarshal(data, &reply) != nil || reply.Error != nil || reply.Result.ProtocolVersion != apicontract.ProtocolVersion || reply.Result.ServerInfo.Name == "" || reply.Result.ServerInfo.Version == "" {
		t.Fatalf("host initialize failed: %s", data)
	}
	if reply.Result.Capabilities["tools"] == nil || reply.Result.Capabilities["extensions"] != nil || !bytes.Contains([]byte(reply.Result.Instructions), []byte("skill://oberth/")) || !bytes.Contains([]byte(reply.Result.Instructions), []byte("If your host has no skill approval")) || bytes.Contains([]byte(reply.Result.Instructions), []byte("Host floor:")) {
		t.Fatalf("blocking host capabilities/instructions missing: %s", data)
	}
	p.hostSend(nil, "notifications/initialized", nil)
}

func checkHostServerRequest(t *testing.T, req rpcRequest, header http.Header) {
	t.Helper()
	if !req.MatchingHeaders(header) || req.Version() != apicontract.ProtocolVersion || !req.ValidMetadata() || req.SupportsTasks() {
		t.Errorf("host request did not use blocking server protocol: %s", req.Params)
	}
	if req.Method != apicontract.SessionEndMethod && !bytes.Contains(req.Metadata().Meta[apicontract.ClientInfoMeta], []byte("example-host")) {
		t.Error("host identity was lost")
	}
}

func TestBridgeHostInitializeListAndCall(t *testing.T) {
	b := fake.Bindings()
	runs := &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Runs: []apicontract.RunRecord{}}}
	b.RunList.Handler = runs
	h := server(t, b)
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		checkHostServerRequest(t, req, r.Header)
		return handlerTransport(h).RoundTrip(r)
	}))
	p := newBridgePeer(t, cfg)
	initializeHost(t, p)
	p.hostSend("list", "tools/list", nil)
	var listed struct {
		Result struct{ Tools []struct{ Name string } }
	}
	data := p.frame()
	if json.Unmarshal(data, &listed) != nil || len(listed.Result.Tools) == 0 || !bytes.Contains(data, []byte(`"name":"run_list"`)) {
		t.Fatalf("host cannot list tools: %s", data)
	}
	p.hostSend("runs", "tools/call", map[string]any{"name": "run_list", "arguments": map[string]any{"limit": 1}})
	data = p.frame()
	if _, refused, _, err := apicontract.ToolPayloadForID(data, json.RawMessage(`"runs"`)); err != nil || refused {
		t.Fatalf("host run_list failed: %s (%v)", data, err)
	}
	inputs, _, calls := runs.Observed()
	if calls != 1 || len(inputs) != 1 || inputs[0].Limit != 1 {
		t.Fatal("run_list was lost or repeated", inputs, calls)
	}
	p.hostSend("ping", "ping", nil)
	if data := p.frame(); !bytes.Contains(data, []byte(`"id":"ping"`)) || bytes.Contains(data, []byte(`"error"`)) {
		t.Fatalf("host ping failed: %s", data)
	}
}

func TestBridgeHostHeldAndTimeout(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(string(mustJSON(timeout)), func(t *testing.T) {
			b := fake.Bindings()
			value := apicontract.WaitResult{TimedOut: timeout}
			if !timeout {
				value.HeldNotices = []model.HeldNotice{{RunID: "12345678", NodeID: "build", PodUID: "pod", Generation: 1}}
			}
			wait := &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Value: value}
			b.RunWait.Handler = wait
			p := newBridgePeer(t, bridgeProfile(t, handlerTransport(server(t, b))))
			initializeHost(t, p)
			p.hostSend("wait", "tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678", "until": "held", "timeout_s": 1800}})
			data := p.frame()
			payload, refused, _, err := apicontract.ToolPayloadForID(data, json.RawMessage(`"wait"`))
			var got apicontract.WaitResult
			if err != nil || refused || json.Unmarshal(payload, &got) != nil || got.TimedOut != timeout || len(got.HeldNotices) != len(value.HeldNotices) {
				t.Fatalf("host blocking wait failed: %s (%v)", data, err)
			}
			inputs, _, calls := wait.Observed()
			if calls != 1 || len(inputs) != 1 || inputs[0].Until != "held" || inputs[0].TimeoutS != 600 {
				t.Fatal("blocking wait cap or condition changed", inputs, calls)
			}
		})
	}
}

func TestBridgeHostTimeoutElapsed(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		now := time.Now //nolint:forbidigo // synctest supplies the clock.
		b := fake.Bindings()
		b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(ctx context.Context) (apicontract.WaitResult, error) {
			deadline, ok := ctx.Deadline()
			if !ok || deadline.Sub(now()) > 605*time.Second {
				t.Error("blocking wait has no bounded deadline")
			}
			time.Sleep(600 * time.Second) //nolint:forbidigo // synctest owns this clock.
			return apicontract.WaitResult{TimedOut: true}, nil
		}}
		cfg := bridgeProfile(t, handlerTransport(server(t, b)))
		cfg.Config.Now = now
		p := newBridgePeer(t, cfg)
		initializeHost(t, p)
		start := now()
		p.hostSend("wait", "tools/call", map[string]any{"name": "run_wait", "arguments": map[string]any{"id": "12345678", "until": "held", "timeout_s": 1800}})
		data := <-p.frames
		payload, refused, _, err := apicontract.ToolPayloadForID(data, json.RawMessage(`"wait"`))
		if err != nil || refused || !bytes.Contains(payload, []byte(`"timed_out":true`)) || now().Sub(start) != 600*time.Second {
			t.Fatalf("blocking timeout did not return within its limit: %s (%v)", data, err)
		}
	})
}

func TestBridgeHostMetadataAndCancellation(t *testing.T) {
	b := fake.Bindings()
	entered, cancelled := make(chan struct{}), make(chan struct{})
	b.RunWait.Handler = &fake.Handler[apicontract.RunWaitArgs, apicontract.WaitResult]{Run: func(ctx context.Context) (apicontract.WaitResult, error) {
		close(entered)
		<-ctx.Done()
		close(cancelled)
		return apicontract.WaitResult{}, ctx.Err()
	}}
	h := server(t, b)
	cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		checkHostServerRequest(t, req, r.Header)
		if req.Method == "tools/call" {
			meta := req.Metadata().Meta
			if string(meta["example.org/opaque"]) != `"preserved"` || string(meta["progressToken"]) != `"progress"` || req.SupportsTasks() {
				t.Error("host metadata or blocking capability changed", string(req.Params))
			}
		}
		return handlerTransport(h).RoundTrip(r)
	}))
	p := newBridgePeer(t, cfg)
	initializeHost(t, p)
	p.hostSend("wait", "tools/call", map[string]any{
		"name": "run_wait", "arguments": map[string]any{"id": "12345678", "until": "held"},
		"_meta": map[string]any{"progressToken": "progress", "example.org/opaque": "preserved",
			apicontract.ClientCapabilitiesMeta: map[string]any{"extensions": map[string]any{apicontract.TasksExtension: map[string]any{}}}},
	})
	<-entered
	p.hostSend("ping", "ping", nil)
	if data := p.frame(); !bytes.Contains(data, []byte(`"id":"ping"`)) {
		t.Fatalf("blocking host wait stalled another request: %s", data)
	}
	p.hostSend(nil, "notifications/cancelled", map[string]any{"requestId": "wait"})
	<-cancelled
	p.hostSend("fence", "ping", nil)
	if data := p.frame(); !bytes.Contains(data, []byte(`"id":"fence"`)) {
		t.Fatalf("cancelled host wait emitted a response: %s", data)
	}
}

func TestBridgeHostDiscoversServerSkill(t *testing.T) {
	p := newBridgePeer(t, bridgeProfile(t, handlerTransport(server(t, fake.Bindings()))))
	initializeHost(t, p)
	p.hostSend("resources", "resources/list", nil)
	var listed struct {
		Result struct{ Resources []struct{ URI string } }
	}
	data := p.frame()
	if json.Unmarshal(data, &listed) != nil || len(listed.Result.Resources) == 0 {
		t.Fatalf("host cannot discover the server skill: %s", data)
	}
	for _, resource := range listed.Result.Resources {
		if bytes.HasSuffix([]byte(resource.URI), []byte("/SKILL.md")) {
			p.hostSend("skill", "resources/read", map[string]string{"uri": resource.URI})
			if data := p.frame(); !bytes.Contains(data, []byte("once per code change")) {
				t.Fatalf("host cannot read server CI guidance: %s", data)
			}
			return
		}
	}
	t.Fatal("server skill entrypoint was not listed")
}
