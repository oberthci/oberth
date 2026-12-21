package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestPageLeasePreservesAudit(t *testing.T) {
	state := leaseFixtureStore(t)
	bindings := fake.Bindings()
	const run = "1234567890abcdef1234567890abcdef"
	bindings.RunLogs.Handler = &fake.Handler[apicontract.RunLogsArgs, apicontract.LogResult]{Value: apicontract.LogResult{ID: run}}
	_, _, server, _ := leaseFixtureAPI(t, state, bindings)
	reply := pageLeaseRead(t, server, pageLeaseCall{path: "/api/runs/" + run + "/logs", booking: "book browser-fixture-session", vendor: "web"})
	leaseID := reply.header.Get(apicontract.AgentLeaseIDHeader)
	if reply.status != http.StatusOK || leaseID == "" {
		t.Fatalf("page log read: HTTP %d: %s", reply.status, reply.body)
	}
	rows, _, err := state.Audit(t.Context(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Action == "run.logs" && row.ResourceID == run && row.Actor == "person" && strings.Contains(row.Details, leaseID) {
			return
		}
	}
	t.Fatal("page log read audit lacks its authenticated actor and lease")
}

func TestPageAndCLILeaseRefusalsHaveTheirOwnRemedies(t *testing.T) {
	_, _, server, _ := leaseFixtureAPI(t, leaseFixtureStore(t), fake.Bindings())
	for vendor, remedy := range map[string]string{
		"web": "Reload the page.",
		"cli": "Run sh fetch-oberth --force, then reconnect or repeat the command.",
	} {
		reply := pageLeaseRead(t, server, pageLeaseCall{path: "/api/runs", vendor: vendor})
		var problem struct{ Reason, Remedy string }
		err := json.Unmarshal([]byte(reply.body), &problem)
		if err != nil || reply.status != http.StatusForbidden || problem.Reason != apicontract.AgentLeaseRequiredReason || problem.Remedy != remedy {
			t.Errorf("%s lease refusal: HTTP %d: %s (%v)", vendor, reply.status, reply.body, err)
		}
	}
}

type pageLeaseCall struct {
	path, booking, vendor string
}

func pageLeaseRead(t *testing.T, server *httptest.Server, call pageLeaseCall) leaseFixtureReply {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL+call.path, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer valid")
	req.Header.Set(apicontract.CommandLeaseVendorHeader, call.vendor)
	if call.booking != "" {
		req.Header.Set(apicontract.CommandLeaseHeader, call.booking)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return leaseFixtureReply{status: resp.StatusCode, header: resp.Header, body: string(body)}
}
