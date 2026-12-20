package client

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"reflect"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestBridgeHostUsesLiveServerInstructionsForAnyVersion(t *testing.T) {
	for _, version := range []string{"2025-06-18", "2025-11-25", apicontract.ProtocolVersion} {
		t.Run(version, func(t *testing.T) {
			h := server(t, fake.Bindings())
			discoveries := 0
			instructions := "Read the server skill."
			cfg := bridgeProfile(t, editHostDiscovery(t, h, func(reply map[string]any) {
				discoveries++
				result := reply["result"].(map[string]any)
				result["instructions"] = instructions
				result["_meta"].(map[string]any)["io.modelcontextprotocol/serverInfo"] = map[string]string{"name": "Oberth", "version": "example-build"}
			}))
			p := newBridgePeer(t, cfg)
			for _, text := range []string{instructions, "Changed server text: \"follow this\".\nRead the resource."} {
				instructions = text
				p.hostSend("init", "initialize", map[string]any{
					"protocolVersion": version, "clientInfo": map[string]string{"name": "example-host", "version": "1"},
				})
				var reply struct {
					Error  any
					Result struct {
						ProtocolVersion, Instructions string
						ServerInfo                    struct{ Name, Version string }
						Capabilities                  map[string]json.RawMessage
					}
				}
				data := p.frame()
				if json.Unmarshal(data, &reply) != nil || reply.Error != nil || reply.Result.Instructions != text || reply.Result.ProtocolVersion != apicontract.ProtocolVersion {
					t.Fatalf("initialize did not forward discovery: %s", data)
				}
				if reply.Result.ServerInfo.Name != "Oberth" || reply.Result.ServerInfo.Version != "example-build" || !reflect.DeepEqual(reply.Result.Capabilities, map[string]json.RawMessage{"tools": json.RawMessage(`{"listChanged":true}`), "resources": json.RawMessage(`{}`)}) {
					t.Fatalf("blocking host metadata changed: %s", data)
				}
			}
			if discoveries != 2 {
				t.Fatalf("got %d discoveries; want one per initialize", discoveries)
			}
		})
	}
}

func TestBridgeHostInitializationUsesServerRefusals(t *testing.T) {
	for _, mismatch := range []bool{false, true} {
		t.Run(string(mustJSON(mismatch)), func(t *testing.T) {
			h := server(t, fake.Bindings())
			cfg := bridgeProfile(t, editHostDiscovery(t, h, func(reply map[string]any) {
				if mismatch {
					reply["result"].(map[string]any)["supportedVersions"] = []string{"2099-01-01"}
				} else {
					delete(reply, "result")
					reply["error"] = map[string]any{"code": -32601, "message": "Method not found."}
				}
			}))
			p := newBridgePeer(t, cfg)
			p.hostSend("init", "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "example-host", "version": "1"}})
			var reply struct {
				ID     string
				Result any
				Error  struct{ Code int }
			}
			data := p.frame()
			code := -32601
			if mismatch {
				code = -32022
			}
			if json.Unmarshal(data, &reply) != nil || reply.ID != "init" || reply.Result != nil || reply.Error.Code != code {
				t.Fatalf("initialize concealed server refusal: %s", data)
			}
		})
	}
}

func editHostDiscovery(t *testing.T, h http.Handler, edit func(map[string]any)) roundTrip {
	t.Helper()
	return roundTrip(func(r *http.Request) (*http.Response, error) {
		req := readBridgeRequest(r)
		checkHostServerRequest(t, req, r.Header)
		resp, err := handlerTransport(h).RoundTrip(r)
		if err != nil || req.Method != "server/discover" {
			return resp, err
		}
		data, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		var reply map[string]any
		if err := json.Unmarshal(data, &reply); err != nil {
			return nil, err
		}
		edit(reply)
		data, err = json.Marshal(reply)
		resp.Body = io.NopCloser(bytes.NewReader(data))
		return resp, err
	})
}

// A host that is refused at its start has no tools for the whole session.
func TestBridgeStartWaitsForRestartingServer(t *testing.T) {
	for _, tc := range []struct {
		method  string
		outage  time.Duration
		stalled bool
	}{
		{"initialize", 20 * time.Second, false},
		{"server/discover", 20 * time.Second, false},
		{"tools/list", 20 * time.Second, false},
		{"initialize", time.Hour, false},
		{"initialize", time.Hour, true},
	} {
		t.Run(fmt.Sprint(tc.method, tc.outage, tc.stalled), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) { checkBridgeStart(t, tc.method, tc.outage, tc.stalled) })
		})
	}
}

func checkBridgeStart(t *testing.T, method string, outage time.Duration, stalled bool) {
	t.Helper()
	now := time.Now //nolint:forbidigo // synctest supplies this clock.
	start := now()
	cfg := bridgeProfile(t, nil)
	// The outage also covers the lease that the first tools/list books.
	cfg.Config.Transport = restartingServer(t, func() bool { return now().Sub(start) >= outage }, stalled)
	cfg.Config.Now, cfg.Config.Wait = now, nil
	p := newBridgePeer(t, cfg)
	params := hostMeta()
	if method == "initialize" {
		params["protocolVersion"], params["clientInfo"] = "2025-11-25", map[string]string{"name": "example-host", "version": "1"}
	}
	p.hostSend("start", method, params)
	var reply struct {
		Result map[string]json.RawMessage
		Error  *struct{ Message string }
	}
	data := <-p.frames
	elapsed := now().Sub(start)
	if err := json.Unmarshal(data, &reply); err != nil {
		t.Fatal(err)
	}
	if outage < reconnectWindow {
		if reply.Error != nil || reply.Result == nil || elapsed != outage {
			t.Fatalf("%s did not wait for the server: elapsed=%s reply=%s", method, elapsed, data)
		}
		return
	}
	checkAbsentServer(t, data, elapsed)
}

func restartingServer(t *testing.T, up func() bool, stalled bool) roundTrip {
	t.Helper()
	h := server(t, fake.Bindings())
	return func(r *http.Request) (*http.Response, error) {
		if up() {
			return withBridgeFixtureLease(handlerTransport(h)).RoundTrip(r)
		}
		if stalled {
			<-r.Context().Done()
			return nil, r.Context().Err()
		}
		return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
	}
}

func checkAbsentServer(t *testing.T, data []byte, elapsed time.Duration) {
	t.Helper()
	var reply struct{ Error *struct{ Message string } }
	if json.Unmarshal(data, &reply) != nil || reply.Error == nil || reply.Error.Message != "Cannot initialize: server unavailable." || !bytes.Contains(data, []byte("Check the connection, then reconnect the bridge.")) || elapsed != reconnectWindow {
		t.Fatalf("absent server: elapsed=%s reply=%s", elapsed, data)
	}
}
