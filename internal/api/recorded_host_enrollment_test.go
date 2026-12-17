package api_test

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"testing"

	"github.com/oberthci/oberth/internal/api"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestMCPRecordedHostEnrollment(t *testing.T) {
	h := &fake.Handler[model.InviteRedemption, model.InviteCertificate]{Value: model.InviteCertificate{Identity: "enrolled"}}
	f := setup(t, func(c *api.Config, _ *apicontract.Bindings) { c.Enroll = h })
	args := model.InviteRedemption{Secret: "invitation", CSR: "request", ServerURL: "https://example.org", CAPin: "pin", SSHPublicKey: "public"}
	params, _ := json.Marshal(map[string]any{"name": "uplink_redeem", "arguments": args, "_meta": json.RawMessage(recordedHostMetadata)})
	wire := apicontract.MCPRequest{JSONRPC: "2.0", ID: json.RawMessage(`"enroll"`), Method: "tools/call", Params: params}
	body, _ := json.Marshal(wire)
	r := httptest.NewRequest("POST", "/mcp/enroll", bytes.NewReader(body))
	r.Header = wire.Headers()
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	f.server.Handler().ServeHTTP(w, r)
	assertSuccess(t, w)
	inputs, _, calls := h.Observed()
	if calls != 1 || len(inputs) != 1 || inputs[0] != args {
		t.Fatal("enrollment was lost or changed", inputs, calls)
	}
}
