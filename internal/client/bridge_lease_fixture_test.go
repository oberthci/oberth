package client

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/publicerr"
	"github.com/oberthci/oberth/internal/stateport"
)

// These transports exercise MCP forwarding independently of the lease store.
// The service tests drive registration and recovery through SQLite.
func withBridgeFixtureLease(rt http.RoundTripper) http.RoundTripper {
	if rt == nil {
		return nil
	}
	return roundTrip(func(req *http.Request) (*http.Response, error) {
		token := req.Header.Get(apicontract.AgentLeaseHeader)
		if token == fake.BridgeLeaseToken {
			token = apicontract.AgentLeaseRegister
			req.Header.Set(apicontract.AgentLeaseHeader, token)
		}
		discover := req.Header.Get("Mcp-Method") == "server/discover" && token == apicontract.AgentLeaseRegister
		if discover && req.GetBody != nil {
			body, _ := req.GetBody()
			if body != nil {
				var wire rpcRequest
				_ = json.NewDecoder(body).Decode(&wire)
				_ = body.Close()
				if string(wire.ID) == `"agent-booking"` {
					_ = req.Body.Close()
					resp := &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}
					fake.BridgeLeaseHeaders(resp.Header)
					return resp, nil
				}
			}
		}
		resp, err := rt.RoundTrip(req)
		if err == nil && discover && resp.StatusCode == http.StatusOK {
			if resp.Header == nil {
				resp.Header = make(http.Header)
			}
			fake.BridgeLeaseHeaders(resp.Header)
		}
		return resp, err
	})
}

func TestBridgeRefusedToolDoesNotBookChildLease(t *testing.T) {
	var bookings int
	remote, err := New(Config{Options: Options{URL: "https://fixture.example"}, Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		resp := &http.Response{StatusCode: http.StatusBadRequest, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}
		if req.Header.Get("Mcp-Method") == "server/discover" {
			bookings++
			resp.StatusCode = http.StatusOK
			fake.BridgeLeaseHeaders(resp.Header)
		}
		return resp, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	remote.bookAgent = true
	remote.bridgeLeases.set("", bridgeLease{token: fake.BridgeLeaseToken, label: "root"})
	params, err := apicontract.WithClientMetadata(json.RawMessage(`{"name":"invented_missing_tool","arguments":{"agent":"child"}}`))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := remote.sendBridgeRPC(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest || bookings != 0 {
		t.Fatalf("refusal HTTP %d made %d bookings", resp.StatusCode, bookings)
	}
}

// A newer server may accept a call that this bridge does not know. The call
// books nothing, but it keeps its agent label and the lease that agent holds.
func TestBridgeUnknownToolKeepsAgentAndLease(t *testing.T) {
	const childToken = "invented-child-lease"
	var sent []string
	remote, err := New(Config{Options: Options{URL: "https://fixture.example"}, Transport: roundTrip(func(req *http.Request) (*http.Response, error) {
		var wire rpcRequest
		if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
			t.Error(err)
		}
		token := req.Header.Get(apicontract.AgentLeaseHeader)
		sent = append(sent, wire.Method+" "+string(wire.Metadata().Meta[apicontract.ClientAgentMeta])+" "+token)
		status := http.StatusOK
		if token == "ended" {
			status = http.StatusUnauthorized
		}
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(remote.Close)
	remote.bookAgent, remote.bridgeAgent = true, "root"
	remote.bridgeLeases.set("", bridgeLease{token: fake.BridgeLeaseToken, label: "root"})
	remote.bridgeLeases.set("child", bridgeLease{token: childToken, label: "child", child: true})
	remote.bridgeLeases.set("late", bridgeLease{token: "ended", label: "late", child: true})
	for _, tc := range []struct{ agent, want string }{
		{"", `tools/call "root" ` + fake.BridgeLeaseToken},
		{"child", `tools/call "child" ` + childToken},
		{"helper", `tools/call "helper" `},
		{"late", `tools/call "late" ended|tools/call "late" `},
	} {
		sent = nil
		arguments := `{}`
		if tc.agent != "" {
			arguments = `{"agent":"` + tc.agent + `"}`
		}
		params, err := apicontract.WithClientMetadata(json.RawMessage(`{"name":"invented_newer_tool","arguments":` + arguments + `}`))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := remote.sendBridgeRPC(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}, nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if got := strings.Join(sent, "|"); got != tc.want {
			t.Errorf("agent %q sent %q, want %q", tc.agent, got, tc.want)
		}
	}
}

func TestBridgeObserverWithoutLeaseGetsPingResult(t *testing.T) {
	status, reply := bridgeUnbookedReply(t, `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"_meta":{"io.oberth/observer":true}}}`)
	if status != http.StatusOK || reply.Result.ResultType != "complete" || reply.Error != nil {
		t.Fatalf("observer response: HTTP %d, %+v", status, reply)
	}
}

func TestBridgeUnknownCallWithoutLeaseGetsUnknownTool(t *testing.T) {
	status, reply := bridgeUnbookedReply(t, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"invented_missing_tool"}}`)
	if status != http.StatusBadRequest || reply.Error == nil || reply.Error.Code != -32602 || reply.Error.Message != "Tool or route is unknown." {
		t.Fatalf("unknown call response: HTTP %d, %+v", status, reply)
	}
}

type bridgeBoundaryReply struct {
	Result struct{ ResultType string }
	Error  *struct {
		Code    int
		Message string
	}
}

func bridgeUnbookedReply(t *testing.T, request string) (int, bridgeBoundaryReply) {
	t.Helper()
	bindings, clock := fake.Bindings(), fake.NewClock()
	registry, err := api.Builtin(bindings)
	if err != nil {
		t.Fatal(err)
	}
	auth := fake.NewAuth(apicontract.Caller{Actor: actor.Actor{Identity: "worker", Kind: "agent", AuthMethod: "bearer"}, CredentialID: "credential"})
	s, err := api.New(api.Config{
		Registry: registry, Auth: auth, Runtime: clock.Runtime(), Classify: publicerr.Classify,
		AgentLeases:  struct{ stateport.AgentLeases }{},
		Observations: fake.NewObservations(bindings, clock.Now, clock.Nonce),
		FailureLog:   slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.BeginDrain)
	c := testClient(t, handlerTransport(s.Handler()), nil)
	c.bookAgent = true
	var rpc rpcRequest
	if err := json.Unmarshal([]byte(request), &rpc); err != nil {
		t.Fatal(err)
	}
	var params map[string]json.RawMessage
	if err := json.Unmarshal(rpc.Params, &params); err != nil {
		t.Fatal(err)
	}
	meta := apicontract.ClientMetadata()
	if raw := params["_meta"]; raw != nil {
		if err := json.Unmarshal(raw, &meta); err != nil {
			t.Fatal(err)
		}
	}
	params["_meta"], _ = json.Marshal(meta)
	rpc.Params, _ = json.Marshal(params)
	body, _ := json.Marshal(rpc)
	resp, err := c.send(t.Context(), http.MethodPost, body, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply bridgeBoundaryReply
	if err := json.NewDecoder(resp.Body).Decode(&reply); err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, reply
}

func TestBridgeAgentFiltersKeepTheCallerLease(t *testing.T) {
	const other = "invented-child-lease"
	for _, tc := range []struct{ tool, agent, explicit, wantLabel, wantToken string }{
		{"issue_list", "agy@dev-box", "", "root", fake.BridgeLeaseToken},
		{"issue_list", "agy", "", "root", fake.BridgeLeaseToken},
		{"run_list", "agy", "", "root", fake.BridgeLeaseToken},
		{"run_list", "other@dev-box", "", "root", fake.BridgeLeaseToken},
		{"issue_list", "other@dev-box", "agy", "agy", other},
		{"issue_lock", "agy", "", "agy", other},
	} {
		t.Run(tc.tool+"/"+tc.agent, func(t *testing.T) {
			calls := 0
			transport := roundTrip(func(req *http.Request) (*http.Response, error) {
				calls++
				checkBridgeCaller(t, req, tc.agent, bridgeLease{label: tc.wantLabel, token: tc.wantToken})
				return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{}`)), Request: req}, nil
			})
			remote, err := New(Config{Options: Options{URL: "https://fixture.example"}, Transport: transport})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(remote.Close)
			remote.bookAgent, remote.bridgeAgent = true, "root"
			remote.bridgeLeases.set("", bridgeLease{token: fake.BridgeLeaseToken, label: "root"})
			remote.bridgeLeases.set("agy", bridgeLease{token: other, label: "agy", child: true})
			meta := apicontract.ClientMetadata()
			if tc.explicit != "" {
				meta[apicontract.ClientAgentMeta], _ = json.Marshal(tc.explicit)
			}
			args := map[string]any{"agent": tc.agent}
			if tc.tool == "issue_lock" {
				args["id"] = 1
			}
			params, err := json.Marshal(map[string]any{"name": tc.tool, "arguments": args, "_meta": meta})
			if err != nil {
				t.Fatal(err)
			}
			resp, err := remote.sendBridgeRPC(t.Context(), rpcRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "tools/call", Params: params}, nil)
			if err != nil {
				t.Fatal(err)
			}
			_ = resp.Body.Close()
			if calls != 1 {
				t.Fatalf("one tool call made %d requests", calls)
			}
		})
	}
}

func checkBridgeCaller(t *testing.T, req *http.Request, agent string, want bridgeLease) {
	t.Helper()
	var wire rpcRequest
	if err := json.NewDecoder(req.Body).Decode(&wire); err != nil {
		t.Error(err)
		return
	}
	var params struct{ Arguments struct{ Agent string } }
	if err := json.Unmarshal(wire.Params, &params); err != nil {
		t.Error(err)
		return
	}
	if wire.Method != "tools/call" || params.Arguments.Agent != agent {
		t.Errorf("got %s with agent %q, want tools/call with %q", wire.Method, params.Arguments.Agent, agent)
	}
	if got := string(wire.Metadata().Meta[apicontract.ClientAgentMeta]); got != `"`+want.label+`"` {
		t.Errorf("got caller %s, want %q", got, want.label)
	}
	if req.Header.Get(apicontract.AgentLeaseHeader) != want.token {
		t.Error("selected the wrong lease")
	}
}
