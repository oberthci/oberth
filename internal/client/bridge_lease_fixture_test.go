package client

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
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
