package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/oberthci/oberth/internal/api/fake"
	"github.com/oberthci/oberth/internal/apicontract"
	"github.com/oberthci/oberth/internal/model"
)

func TestIssueLockCLIAccount(t *testing.T) {
	b := fake.Bindings()
	handler := b.IssueLock.Handler.(*fake.Handler[apicontract.IssueLockArgs, model.IssueLock])
	a, _, diag := fixture(t, b)
	if code := a.run(t.Context(), []string{"issue", "lock", "1", "--account", "alice@example.com", "--host", "node-1"}); code != 0 {
		t.Fatal(code, diag.String())
	}
	inputs, _, _ := handler.Observed()
	if len(inputs) != 1 || inputs[0].Account != "al*@ex*.com" || inputs[0].Host != "node-1" {
		t.Fatal("CLI did not mask the display identity", inputs)
	}
}

func TestMCPAccountKeepsCheckoutProfileAndMasks(t *testing.T) {
	b := fake.Bindings()
	handler := b.IssueLock.Handler.(*fake.Handler[apicontract.IssueLockArgs, model.IssueLock])
	a, diag := boundMCPApplication(t, b)
	// Account alone must not count as an explicit empty --profile.
	a.git = func(_ context.Context, args []string) (string, error) {
		if strings.Join(args, " ") != "config --local --get oberth.uplinkProfile" {
			t.Error("unexpected git invocation", args)
		}
		return "pinned", nil
	}
	enc, dec := mcpPeer(t, a, []string{"mcp", "--account", "alice@example.com"})
	if err := enc.Encode(modernMCPFrame(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "issue_lock", "arguments": map[string]any{"id": 1}}})); err != nil {
		t.Fatal(err)
	}
	var reply json.RawMessage
	if err := dec.Decode(&reply); err != nil {
		t.Fatal(err, diag.String())
	}
	inputs, _, _ := handler.Observed()
	if len(inputs) != 1 || inputs[0].Account != "al*@ex*.com" {
		t.Fatal("bridge account flag did not reach claim", string(reply), inputs)
	}
}

func TestIssueCLIDeclaredVendor(t *testing.T) {
	for _, tool := range []string{"lock", "update"} {
		for _, vendor := range []string{"claude", "chatgpt", "gemini", "other"} {
			t.Run(tool+"/"+vendor, func(t *testing.T) {
				b := fake.Bindings()
				a, _, diag := fixture(t, b)
				if code := a.run(t.Context(), []string{"issue", tool, "1", "--agent", "lane", "--host", "node", "--vendor", vendor}); code != 0 {
					t.Fatal(code, diag.String())
				}
				var input any
				if tool == "lock" {
					inputs, _, _ := b.IssueLock.Handler.(*fake.Handler[apicontract.IssueLockArgs, model.IssueLock]).Observed()
					input = inputs[0]
				} else {
					inputs, _, _ := b.IssueUpdate.Handler.(*fake.Handler[apicontract.IssueUpdateArgs, apicontract.IssueResult]).Observed()
					input = inputs[0]
				}
				raw, _ := json.Marshal(input)
				var fields map[string]any
				if err := json.Unmarshal(raw, &fields); err != nil {
					t.Fatal(err)
				}
				if fields["vendor"] != vendor {
					t.Fatalf("vendor lost: %s", raw)
				}
			})
		}
	}
}
