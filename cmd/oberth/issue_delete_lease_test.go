package main

import (
	"encoding/json"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
)

func TestIssueDeleteCarriesHolderSessionCLIAndMCP(t *testing.T) {
	t.Setenv("OBERTH_AGENT", "lane")
	b := fake.Bindings()
	handler := b.IssueDelete.Handler.(*fake.Handler[apicontract.IssueDeleteArgs, apicontract.IssueResult])
	a, _, diag := fixture(t, b)
	if code := a.run(t.Context(), []string{"issue", "delete", "1", "--agent", "lane", "--host", "node"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	inputs, _, _ := handler.Observed()
	if len(inputs) != 1 || inputs[0].Agent != "lane" || inputs[0].Host != "node" {
		t.Fatal(inputs)
	}
	a, diag = boundMCPApplication(t, b)
	enc, dec := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
	if err := enc.Encode(modernMCPFrame(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "issue_delete", "arguments": map[string]any{"id": 1, "agent": "helper", "host": "spoof"}}})); err != nil {
		t.Fatal(err)
	}
	var reply json.RawMessage
	if err := dec.Decode(&reply); err != nil {
		t.Fatal(err, diag.String())
	}
	inputs, _, _ = handler.Observed()
	// The bridge keeps the helper's unverified agent label but declares the host (#2614).
	if len(inputs) != 2 || inputs[1].Agent != "helper" || inputs[1].Host == "" || inputs[1].Host == "spoof" {
		t.Fatal(string(reply), inputs)
	}
}
