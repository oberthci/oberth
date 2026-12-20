package service_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/client"
	"github.com/oberthci/oberth/internal/model"
)

func TestChannelAgentLeaseSharesOneRosterRowAndRenewsOnReads(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	t.Setenv("OBERTH_AGENT", "worker-one")
	t.Setenv("OBERTH_AGENT_SESSION", "shared-agent-instance")
	peer := startBookingBridge(t, handler, "openai", false)
	label, err := client.LocalIssueSession("worker-one")
	if err != nil {
		t.Fatal(err)
	}
	booked := channelLeaseCall(t, handler, apicontract.AgentLeaseRegister, "server/discover", label, true, false)
	token := booked.Header().Get(apicontract.AgentLeaseHeader)
	if booked.Code != http.StatusOK || token == "" {
		t.Fatalf("channel booking: %d %s", booked.Code, booked.Body.String())
	}
	if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != 1 {
		t.Fatalf("bridge and channel projected as %d rows", page.Agents.Count)
	}
	p.f.offset.Add(int64(14 * time.Minute))
	read := channelLeaseCall(t, handler, token, "tools/call", label, false, false)
	if read.Code != http.StatusOK {
		t.Fatalf("channel read: %d %s", read.Code, read.Body.String())
	}
	p.f.offset.Add(int64(2 * time.Minute))
	if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != 1 {
		t.Fatalf("channel failed to renew independently: %d rows", page.Agents.Count)
	}
	end := channelLeaseCall(t, handler, token, apicontract.SessionEndMethod, label, false, true)
	if end.Code != http.StatusAccepted {
		t.Fatalf("lease end: %d %s", end.Code, end.Body.String())
	}
	if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != 0 {
		t.Fatalf("ended channel remained live: %d rows", page.Agents.Count)
	}
	peer.close(t)
}

func channelLeaseCall(t *testing.T, handler http.Handler, token, method string, label model.IssueSession, book, end bool) *httptest.ResponseRecorder {
	t.Helper()
	meta := apicontract.ClientMetadata()
	meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"channel-process-session"`)
	meta[apicontract.ClientAgentMeta], _ = json.Marshal(label.Agent)
	meta[apicontract.ClientHostMeta], _ = json.Marshal(label.Host)
	params := map[string]any{"_meta": meta}
	if book {
		meta[apicontract.AgentBookingMeta] = json.RawMessage(`0`)
		meta[apicontract.AgentLeaseSourceMeta] = json.RawMessage(`"channel"`)
		meta[apicontract.AgentLeaseGroupMeta] = json.RawMessage(`"shared-agent-instance"`)
	}
	if method == "tools/call" {
		meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
		params["name"] = "events_wait"
		params["arguments"] = apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: model.CIFactKinds()}
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", Method: method}
	if !end {
		wire.ID = json.RawMessage(`1`)
	}
	wire.Params, _ = json.Marshal(params)
	body, _ := json.Marshal(wire)
	request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	request.Header = wire.Headers()
	request.Header.Set("Content-Type", "application/json")
	return sendLeaseRequest(handler, token, request)
}
