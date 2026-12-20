package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stateport"
)

type unavailableAgentBookings struct{ stateport.AgentLeases }

func (unavailableAgentBookings) BookAgentLease(context.Context, string, stateport.AgentLease, string) (bool, error) {
	return false, errors.New("private storage fault")
}

func TestAgentBookingStorageFailureIsScopedToDiscovery(t *testing.T) {
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.AgentLeases = unavailableAgentBookings{} })
	who := admin()
	who.Actor.Admin, who.Actor.Kind = false, "agent"
	f.auth.Set(who, nil)
	params := `{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0001","io.oberth/agent":"lane","io.oberth/agentBooking":0}}`
	for _, tc := range []struct {
		name, params string
		want         string
	}{
		{"tools bridge", params, "Agent booking unavailable."},
		{"standalone", `{}`, ""},
		{"channel", `{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0002"}}`, ""},
		{"observer", `{"_meta":{"io.oberth/leaseSession":"ordinary-bridge-0003","io.oberth/agentBooking":0,"io.oberth/observer":true}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var params apicontract.MCPParams
			if err := json.Unmarshal([]byte(tc.params), &params); err != nil {
				t.Fatal(err)
			}
			meta := apicontract.ClientMetadata()
			for key, value := range params.Meta {
				meta[key] = value
			}
			params.Meta = meta
			rawParams, _ := json.Marshal(params)
			wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage("1"), Method: "server/discover", Params: rawParams}
			raw, _ := json.Marshal(wire)
			r := httptest.NewRequest("POST", "/mcp", bytes.NewReader(raw))
			r.Header = wire.Headers()
			r.Header.Set("Content-Type", "application/json")
			r.Header.Set("Authorization", "Bearer valid")
			w := httptest.NewRecorder()
			f.server.Handler().ServeHTTP(w, r)
			var reply struct {
				Result json.RawMessage
				Error  struct{ Message string }
			}
			if err := json.Unmarshal(w.Body.Bytes(), &reply); err != nil || w.Code != 200 || reply.Error.Message != tc.want ||
				(reply.Result != nil) != (tc.want == "") || strings.Contains(w.Body.String(), "private storage fault") {
				t.Fatalf("discovery: %d %s (%v)", w.Code, w.Body, err)
			}
		})
	}
}
