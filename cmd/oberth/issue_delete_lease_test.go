package main

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/oberthci/oberth/internal/actor"
	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/store"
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
	reply := deleteIssueThroughBridge(t, b)
	inputs, callers, _ := handler.Observed()
	if len(inputs) != 2 || inputs[1].Agent != "helper" || inputs[1].Host == "" || inputs[1].Host == "spoof" {
		t.Fatal(string(reply), inputs)
	}
	if callers[1].AgentLease.Label.Agent != "helper" || callers[1].Agent != "helper" {
		t.Fatal("first tool call did not book the helper’s child lease")
	}
}

func deleteIssueThroughBridge(t *testing.T, b apicontract.Bindings) json.RawMessage {
	t.Helper()
	leases, err := openDefaultFixtureStore(t, filepath.Join(t.TempDir(), "state.db"), store.DefaultOptions(fake.NewClock().Now))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = leases.Close() })
	caller := apicontract.Caller{Actor: actor.Actor{Identity: "operator", Kind: "agent"}, CredentialID: "credential"}
	a, _, diag := fixtureAgentLeases(t, b, caller, leases)
	a = withMCPProfile(t, a)
	enc, dec := mcpPeer(t, a, []string{"mcp", "--profile", "pinned"})
	if err := enc.Encode(modernMCPFrame(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "issue_delete", "arguments": map[string]any{"id": 1, "agent": "helper", "host": "node-a"}}})); err != nil {
		t.Fatal(err)
	}
	var reply json.RawMessage
	if err := dec.Decode(&reply); err != nil {
		t.Fatal(err, diag.String())
	}
	return reply
}
