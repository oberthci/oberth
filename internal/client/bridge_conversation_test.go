package client

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

// Captured on Linux with agy 1.6.3; home paths and identifiers are invented.
func TestBridgeRecordedConversation(t *testing.T) {
	b := fake.Bindings()
	var seen []apicontract.Caller
	b.SystemStatus.Handler = apicontract.HandlerFunc[apicontract.SystemStatusArgs, apicontract.SystemStatus](func(_ context.Context, c apicontract.Caller, _ apicontract.SystemStatusArgs) (apicontract.Call[apicontract.SystemStatus], error) {
		seen = append(seen, c)
		return func(context.Context) (apicontract.SystemStatus, error) { return apicontract.SystemStatus{}, nil }, nil
	})
	p := newBridgePeer(t, bridgeProfile(t, handlerTransport(server(t, b))))
	call := replayConversationFrames(t, p)
	// This server books no bridge lease: other conversations keep the bridge's
	// one claim session, as today. Leased bridges: TestRecordedConversationClaims.
	var params map[string]json.RawMessage
	_ = json.Unmarshal(call.Params, &params)
	var meta map[string]json.RawMessage
	_ = json.Unmarshal(params["_meta"], &meta)
	delete(meta, "antigravity.google/root_conversation_id")
	meta["antigravity.google/conversation_id"] = json.RawMessage(`"aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"`)
	params["_meta"], _ = json.Marshal(meta)
	p.hostSend(5, "tools/call", params)
	_ = p.frame()
	meta["antigravity.google/root_conversation_id"] = json.RawMessage(`"11111111-2222-4333-8444-555555555555"`)
	params["_meta"], _ = json.Marshal(meta)
	p.hostSend(6, "tools/call", params)
	_ = p.frame()
	if len(seen) != 3 {
		t.Fatalf("calls = %d", len(seen))
	}
	for _, c := range seen {
		if c.ClientName != "antigravity-client" || c.AgentVendor != "gemini" || c.LeaseSession == "" {
			t.Fatalf("host identity lost: %+v", c)
		}
	}
	if seen[0].LeaseSession != seen[1].LeaseSession || seen[0].LeaseSession != seen[2].LeaseSession {
		t.Fatal("conversation split the session of a bridge without a lease")
	}
}

func replayConversationFrames(t *testing.T, p *bridgePeer) rpcRequest {
	t.Helper()
	var call rpcRequest
	raw, err := os.ReadFile("testdata/agy-mcp-in.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	for scanner.Scan() {
		var req rpcRequest
		if err := json.Unmarshal(scanner.Bytes(), &req); err != nil {
			t.Fatal(err)
		}
		if _, err := p.input.Write(append(bytes.Clone(scanner.Bytes()), '\n')); err != nil {
			t.Fatal(err)
		}
		if len(req.ID) == 0 {
			continue
		}
		data := p.frame()
		checkConversationReply(t, req, data)
		switch req.Method {
		case "server/discover":
			if !bytes.Contains(data, []byte("2026-07-28")) {
				t.Fatal("discovery lost protocol")
			}
		case "tools/list":
			if !bytes.Contains(data, []byte(`"name":"system_status"`)) {
				t.Fatal("tools lost")
			}
		case "tools/call":
			call = req
		}
	}
	if err := scanner.Err(); err != nil {
		t.Fatal(err)
	}
	return call
}

func checkConversationReply(t *testing.T, req rpcRequest, data []byte) {
	t.Helper()
	if req.Method == "subscriptions/listen" {
		if !bytes.Contains(data, []byte("notifications/subscriptions/acknowledged")) {
			t.Fatal("subscription not acknowledged")
		}
		return
	}
	var reply struct {
		Error  json.RawMessage
		Result json.RawMessage
	}
	if json.Unmarshal(data, &reply) != nil || reply.Error != nil || reply.Result == nil {
		t.Fatalf("%s: %s", req.Method, data)
	}
}
