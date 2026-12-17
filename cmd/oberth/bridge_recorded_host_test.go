package main

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/stepmodel"
)

func TestBridgeRecordedHostFrameListsAndCallsTools(t *testing.T) {
	bindings := fake.Bindings()
	run := stepmodel.RunSummary{ID: "1234567890abcdef1234567890abcdef", Status: stepmodel.RunRunning}
	runs := &fake.Handler[apicontract.RunListArgs, apicontract.RunPage]{Value: apicontract.RunPage{Total: 1, Runs: []apicontract.RunRecord{{RunSummary: run}}}}
	bindings.RunList.Handler = runs
	a, diag := boundMCPApplication(t, bindings)
	encode, decode := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
	// Recorded modern-host metadata, with only the client name anonymized.
	// Do not use modernMCPFrame: the host supplies its own metadata.
	meta := json.RawMessage(`{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"example-host","version":"2.1.352"},"io.modelcontextprotocol/clientCapabilities":{"extensions":{"io.modelcontextprotocol/tasks":{}}}}`)
	for _, row := range []struct {
		id, method, want string
		params           map[string]any
	}{
		{"server-discover-probe-1", "server/discover", `"supportedVersions":["2026-07-28"]`, map[string]any{}},
		{"list", "tools/list", `"name":"run_list"`, map[string]any{}},
		{"runs", "tools/call", run.ID, map[string]any{"name": "run_list", "arguments": map[string]any{"limit": 1}}},
	} {
		row.params["_meta"] = meta
		if err := encode.Encode(map[string]any{"jsonrpc": "2.0", "id": row.id, "method": row.method, "params": row.params}); err != nil {
			t.Fatal(err)
		}
		var reply struct {
			ID            string
			Error, Result json.RawMessage
		}
		if err := decode.Decode(&reply); err != nil || reply.Error != nil || reply.ID != row.id || !bytes.Contains(reply.Result, []byte(row.want)) {
			t.Fatalf("recorded host %s failed: %+v (%v), %s", row.method, reply, err, diag.String())
		}
	}
	inputs, _, calls := runs.Observed()
	if calls != 1 || len(inputs) != 1 || inputs[0].Limit != 1 {
		t.Fatal("run_list was lost or repeated", inputs, calls)
	}
}
