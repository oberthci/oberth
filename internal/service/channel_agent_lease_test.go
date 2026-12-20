package service_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	probe := channelLeaseProbe{handler: handler, label: label}
	booked := probe.call(t, apicontract.AgentLeaseRegister, "server/discover")
	token := booked.Header().Get(apicontract.AgentLeaseHeader)
	if booked.Code != http.StatusOK || token == "" {
		t.Fatalf("channel booking: %d %s", booked.Code, booked.Body.String())
	}
	if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != 1 {
		t.Fatalf("bridge and channel projected as %d rows", page.Agents.Count)
	}
	p.f.offset.Add(int64(14 * time.Minute))
	read := probe.call(t, token, "tools/call")
	if read.Code != http.StatusOK {
		t.Fatalf("channel read: %d %s", read.Code, read.Body.String())
	}
	p.f.offset.Add(int64(2 * time.Minute))
	if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != 1 {
		t.Fatalf("channel failed to renew independently: %d rows", page.Agents.Count)
	}
	end := probe.call(t, token, apicontract.SessionEndMethod)
	if end.Code != http.StatusAccepted {
		t.Fatalf("lease end: %d %s", end.Code, end.Body.String())
	}
	if page := issueBookingWire(t, handler, "/api/issues?workspace=true"); page.Agents.Count != 0 {
		t.Fatalf("ended channel remained live: %d rows", page.Agents.Count)
	}
	peer.close(t)
}

// One agent's channel and tools bridge both name the issue: one name on its row (#2641).
func TestChannelAndBridgeNameTheIssueOnce(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	issue := createTask(t, p, "origin", "Inventory review")
	t.Setenv("OBERTH_ISSUE", strconv.FormatInt(issue.ID, 10))
	t.Setenv("OBERTH_AGENT", "worker-one")
	t.Setenv("OBERTH_AGENT_SESSION", "shared-agent-instance")
	peer := startBookingBridge(t, handler, "openai", false)
	defer peer.close(t)
	label, err := client.LocalIssueSession("worker-one")
	if err != nil {
		t.Fatal(err)
	}
	probe := channelLeaseProbe{handler: handler, label: label, issue: issue.ID}
	if booked := probe.call(t, apicontract.AgentLeaseRegister, "server/discover"); booked.Code != http.StatusOK {
		t.Fatalf("channel booking: %d %s", booked.Code, booked.Body.String())
	}
	page := issueBookingWire(t, handler, "/api/issues?workspace=true&view=open")
	if page.Agents.Count != 1 || len(page.Issues) != 1 || page.Issues[0].Agents == nil {
		t.Fatalf("one agent with two leases: roster %d, issues %d", page.Agents.Count, len(page.Issues))
	}
	if rows := page.Issues[0].Agents.Rows; len(rows) != 1 || rows[0].Agent != "worker-one" {
		t.Fatalf("one agent with two leases on the row: %+v", rows)
	}
}

func TestBrowserBooksOnlyWithAnAgentCredential(t *testing.T) {
	p, handler, _ := agentBookingAPI(t)
	for _, test := range []struct {
		token string
		live  int
	}{{"observer", 0}, {"valid", 1}} {
		request := httptest.NewRequest(http.MethodGet, "/api/issues?workspace=true", nil)
		request.Header.Set("Authorization", "Bearer "+test.token)
		request.Header.Set(apicontract.CommandLeaseHeader, "book browser-fixture-session")
		request.Header.Set(apicontract.CommandLeaseVendorHeader, "web")
		reply := httptest.NewRecorder()
		handler.ServeHTTP(reply, request)
		rows, err := p.state.LiveAgentLeases(t.Context(), p.f.c.Now())
		if reply.Code != http.StatusOK || len(rows) != test.live || err != nil {
			t.Fatalf("browser status %d, live rows %d, error %v", reply.Code, len(rows), err)
		}
		if len(rows) != 0 && rows[0].Vendor != "other" {
			t.Fatal("browser added a vendor label", rows[0].Vendor)
		}
	}
}

type channelLeaseProbe struct {
	handler http.Handler
	label   model.IssueSession
	issue   int64
}

func (p channelLeaseProbe) call(t *testing.T, token, method string) *httptest.ResponseRecorder {
	t.Helper()
	meta := apicontract.ClientMetadata()
	meta[apicontract.LeaseSessionMeta] = json.RawMessage(`"channel-process-session"`)
	meta[apicontract.ClientAgentMeta], _ = json.Marshal(p.label.Agent)
	meta[apicontract.ClientHostMeta], _ = json.Marshal(p.label.Host)
	params := map[string]any{"_meta": meta}
	if method == "server/discover" {
		meta[apicontract.AgentBookingMeta], _ = json.Marshal(p.issue)
		meta[apicontract.AgentLeaseSourceMeta] = json.RawMessage(`"channel"`)
		meta[apicontract.AgentLeaseGroupMeta] = json.RawMessage(`"shared-agent-instance"`)
	}
	if method == "tools/call" {
		meta[apicontract.ObserverMeta] = json.RawMessage(`true`)
		params["name"] = "events_wait"
		params["arguments"] = apicontract.EventsWaitArgs{Own: true, Snapshot: true, Kinds: model.CIFactKinds()}
	}
	wire := apicontract.MCPRequest{JSONRPC: "2.0", Method: method}
	if method != apicontract.SessionEndMethod {
		wire.ID = json.RawMessage(`1`)
	}
	wire.Params, _ = json.Marshal(params)
	body, _ := json.Marshal(wire)
	request := httptest.NewRequest(http.MethodPost, "/mcp", bytes.NewReader(body))
	request.Header = wire.Headers()
	request.Header.Set("Content-Type", "application/json")
	return sendLeaseRequest(p.handler, token, request)
}
