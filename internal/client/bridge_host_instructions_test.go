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

func TestBridgeHostInitializationHasShortOutageBudget(t *testing.T) {
	for _, stalled := range []bool{false, true} {
		t.Run(fmt.Sprint(stalled), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				now := time.Now //nolint:forbidigo // synctest supplies this clock.
				start := now()
				var diagnostic bytes.Buffer
				calls := 0
				cfg := bridgeProfile(t, roundTrip(func(r *http.Request) (*http.Response, error) {
					calls++
					if stalled {
						<-r.Context().Done()
						return nil, r.Context().Err()
					}
					return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
				}))
				cfg.Config.Now = now
				cfg.Config.Wait = nil
				cfg.Diagnostic = &diagnostic
				p := newBridgePeer(t, cfg)
				p.hostSend("init", "initialize", map[string]any{"protocolVersion": "2025-11-25", "clientInfo": map[string]string{"name": "example-host", "version": "1"}})
				data := <-p.frames
				elapsed := now().Sub(start)
				if calls != 1 || elapsed > 5*time.Second || !bytes.Contains(data, []byte("Cannot initialize: server unavailable.")) || !bytes.Contains(data, []byte("Check the connection, then reconnect the bridge.")) || diagnostic.Len() != 0 {
					t.Fatalf("startup outage: calls=%d elapsed=%s diagnostic=%q reply=%s", calls, elapsed, diagnostic.String(), data)
				}
			})
		})
	}
}
